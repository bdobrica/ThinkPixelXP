import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory, origin, api] = process.argv.slice(2);
const token = (await readFile(join(directory, 'reader'), 'utf8')).trim();
const writer = (await readFile(join(directory, 'latency-writer'), 'utf8')).trim();
const makeHeaders = credential => ({ Authorization: `Bearer ${credential}` });
const headers = makeHeaders(token);
const latency = version => `${api}/iterations/support-ab/${version}/serving-latency`;
const failures = (version, variant) => `${api}/iterations/support-ab/${version}/serving-failures?variant_id=${variant}`;
assert.equal((await fetch(latency(1))).status, 401);
assert.equal((await fetch(latency(1), { headers: makeHeaders(writer) })).status, 401);
assert.equal((await fetch(latency(1).replace('/test/', '/elsewhere/'), { headers })).status, 403);
assert.equal((await fetch(api + '/serving-latency', { method: 'POST', headers })).status, 401);
assert.equal((await fetch(latency(3), { headers })).status, 404);
const response = await fetch(latency(1), { headers });
assert.equal(response.status, 200);
assert.equal(response.headers.get('cache-control'), 'no-store');
assert.deepEqual(await response.json(), {
  schema_version: '1.0.0',
  arms: [
    { variant_id: 'A', measured_executions: 1, mean_duration_ms: 400 },
  ],
});

const costs = await fetch(latency(1) + '?schema_version=1.1.0', { headers });
assert.equal(costs.status, 200);
assert.deepEqual(await costs.json(), {
  schema_version: '1.1.0',
  arms: [
    { variant_id: 'A', measured_executions: 1, mean_duration_ms: 400,
      cost: { total_usd_micros: '10', measured_executions: 1 } },
  ],
});
assert.equal((await fetch(latency(1) + '?schema_version=2.0.0', { headers })).status, 400);

const telemetry = await fetch(latency(1) + '?schema_version=1.2.0', { headers });
assert.equal(telemetry.status, 200);
assert.deepEqual(await telemetry.json(), {
  schema_version: '1.2.0',
  arms: [
    { variant_id: 'A', measured_executions: 1, mean_duration_ms: 400,
      cost: { total_usd_micros: '10', measured_executions: 1 } },
  ],
  outcomes: [
    { variant_id: 'A', completed: 1, failed: 0 },
    { variant_id: 'B', completed: 0, failed: 1 },
  ],
});

const span = JSON.parse(await readFile(join(directory, 'B', 'span.json'), 'utf8'));
const traceUI = (await readFile(join(directory, 'trace-ui-url'), 'utf8')).trim();
const candidateFailures = failures(1, 'B');
assert.equal((await fetch(candidateFailures)).status, 401);
assert.equal((await fetch(candidateFailures, { headers: makeHeaders(writer) })).status, 401);
assert.equal((await fetch(candidateFailures.replace('/test/', '/elsewhere/'), { headers })).status, 403);
assert.equal((await fetch(failures(3, 'B'), { headers })).status, 404);
assert.equal((await fetch(failures(1, ''), { headers })).status, 400);
const failurePage = await fetch(candidateFailures, { headers });
assert.equal(failurePage.status, 200);
assert.equal(failurePage.headers.get('cache-control'), 'no-store');
assert.deepEqual(await failurePage.json(), {
  schema_version: '1.3.0',
  failures: [{ execution_id: span['execution.id'], trace: { trace_id: span.trace_id, span_id: span.span_id } }],
});
for (const url of [failures(1, 'A'), failures(2, 'B')]) {
  const response = await fetch(url, { headers });
  assert.equal(response.status, 200);
  assert.deepEqual(await response.json(), { schema_version: '1.3.0', failures: [] });
}

const { send, attach, close } = launchChromium(executable, directory);
try {
  const { targetId } = await send('Target.createTarget', {
    url: `${origin}/experiments?organization=org-demo&project=project-demo&environment=test&experiment=support-ab&version=1`,
  });
  const page = await attach(targetId);
  await waitFor('the experiment form', () => page("document.readyState === 'complete' && Boolean(document.querySelector('#lookup'))"));
  await page(`
    document.querySelector('#read-token').value = ${JSON.stringify(token)};
    document.querySelector('#lookup button').click();
  `);
  await waitFor('the first iteration', () => page("!document.querySelector('#overview').hidden"));
  assert.equal(await page("document.querySelector('#iteration-heading').textContent"), 'support-ab · Iteration 1');
  assert.equal(await page("document.querySelector('#readiness').textContent"), 'Analysis preview unavailable');
  const rows = table => page(`
    Array.from(document.querySelectorAll('#${table} tr'), row =>
      Array.from(row.cells, cell => cell.textContent))
  `);
  assert.deepEqual(await rows('serving-outcome-arms'), [
    ['Control (A)', '1', '0', '0% (0 of 1)'],
    ['Candidate (B)', '0', '1', '100% (1 of 1)'],
  ]);
  assert.deepEqual(await rows('serving-latency-arms'), [
    ['Control (A)', '400 ms', '1', '10 USD micros', '1'],
    ['Candidate (B)', '—', '0', '—', '0'],
  ]);
  assert.match(await page("document.querySelector('#variants [data-variant=A]').innerText"), /support v1/);
  assert.match(await page("document.querySelector('#variants [data-variant=B]').innerText"), /support v2/);
  assert.equal(await page("Boolean(document.querySelector('#serving-outcome-arms [data-variant=A] button'))"), false);
  await page("document.querySelector('#serving-outcome-arms [data-variant=B] button').click()");
  const href = await waitFor('the candidate runtime link', () => page("document.querySelector('#serving-failures a')?.href"));
  assert.equal(await page("document.querySelector('#serving-failures code').textContent"), span['execution.id']);
  assert.equal(href, `${traceUI}/trace/${span.trace_id}?uiFind=${span.span_id}`);
  await page("document.querySelector('#serving-failures a').click()", true);
  const traceTab = await waitFor('the runtime trace tab', async () => {
    const { targetInfos } = await send('Target.getTargets');
    return targetInfos.find(target => target.url === href);
  });
  const tracePage = await attach(traceTab.targetId);
  const trace = await waitFor('the recorded runtime span', () => tracePage('document.body?.innerText'));
  assert.deepEqual(JSON.parse(trace), span);
  assert.equal(span['execution.purpose'], 'production');
  await page(`
    (() => {
      const iteration = document.querySelector('#iteration-choice');
      iteration.value = '2';
      iteration.dispatchEvent(new Event('change'));
    })()
  `);
  await waitFor('the second iteration', () => page("!document.querySelector('#overview').hidden"));
  assert.equal(await page("document.querySelector('#iteration-heading').textContent"), 'support-ab · Iteration 2');
  assert.deepEqual(await rows('serving-outcome-arms'), [['Control (A)', '0', '0', '—'], ['Candidate (B)', '0', '0', '—']]);
  assert.deepEqual(await rows('serving-latency-arms'), [['Control (A)', '—', '0', '—', '0'], ['Candidate (B)', '—', '0', '—', '0']]);
  assert.equal(await page("document.querySelector('#serving-failures').hidden"), true);
} finally {
  await close();
}
