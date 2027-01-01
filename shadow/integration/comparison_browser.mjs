import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory, origin, tokenFile] = process.argv.slice(2);
const comparison = JSON.parse(await readFile(join(directory, 'comparison.json'), 'utf8'));
const token = (await readFile(tokenFile, 'utf8')).trim();
const { send, attach, close } = launchChromium(executable, directory);

try {
  const { targetId } = await send('Target.createTarget', { url: `${origin}/comparisons` });
  const page = await attach(targetId);
  // Follow the browser comparison quick start using the actual serving run's ID.
  await waitFor('the comparison form', () => page(`
    document.readyState === 'complete' && Boolean(document.querySelector('#comparison-id'))
  `));
  await page(`
    document.querySelector('#comparison-id').value = ${JSON.stringify(comparison.comparison_id)};
    document.querySelector('#operator-token').value = ${JSON.stringify(token)};
    document.querySelector('button').click();
  `);
  const links = {};
  for (const arm of ['control', 'candidate']) {
    const expected = comparison[arm];
    links[arm] = await waitFor(`${arm} measurements and trace link`, () => page(`
      document.querySelector('#${arm} a')?.href
    `));
    const card = await page(`document.querySelector('#${arm}').innerText`);
    assert.ok(card.includes('Completed'));
    assert.ok(card.includes(`${expected.cost.micros} USD micros`));
    assert.ok(card.includes(`${expected.duration_ms} ms`));
    const trace = new URL(links[arm]);
    assert.equal(trace.pathname, `/jaeger/trace/${expected.trace.trace_id}`);
    assert.equal(trace.searchParams.get('uiFind'), expected.trace.span_id);
  }
  assert.notEqual(new URL(links.control).pathname, new URL(links.candidate).pathname);
  assert.ok(await page(`(() => {
    const control = document.querySelector('#control').getBoundingClientRect();
    const candidate = document.querySelector('#candidate').getBoundingClientRect();
    return candidate.top === control.top && candidate.left >= control.right;
  })()`));
  assert.equal(await page(`document.querySelector('#operator-token').value`), '');
  const events = await page(`Array.from(document.querySelectorAll('#candidate-events li'), item => item.innerText)`);
  assert.equal(events.length, 3);
  assert.match(events[0], /Model fallback\s+ticket-primary → ticket-backup\s+Provider unavailable/);
  assert.match(events[1], /Tool\s+write-ticket\s+Denied/);
  assert.match(events[2], /Guardrail\s+ticket-reply-policy\s+After model · Allow/);

  assert.equal(await page(`document.querySelector('#candidate a').textContent`), 'Open candidate trace');
  await page(`document.querySelector('#candidate a').click()`, true);
  const traceTab = await waitFor('the candidate trace tab', async () => {
    const { targetInfos } = await send('Target.getTargets');
    return targetInfos.find(target => target.url === links.candidate);
  });
  const tracePage = await attach(traceTab.targetId);
  const span = await waitFor('the candidate span', () => tracePage('document.body?.innerText'));
  assert.ok(span.includes('pipeline.turn'));
  assert.ok(span.includes(`execution.id=${comparison.candidate.execution_id}`));
  assert.ok(span.includes('execution.purpose=shadow'));
} finally {
  await close();
}
