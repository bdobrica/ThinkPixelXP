import assert from 'node:assert/strict';
import { readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';

import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory, origin, api, stage] = process.argv.slice(2);
assert.ok(['initial', 'refreshed'].includes(stage));
const refreshed = stage === 'refreshed';
const suffix = refreshed ? '-next' : '';
const token = (await readFile(join(directory, 'reader'), 'utf8')).trim();
const plan = JSON.parse(await readFile(join(directory, 'plan.json'), 'utf8'));
const projection = JSON.parse(await readFile(join(directory, `projection${suffix}.json`), 'utf8'));
const cli = JSON.parse(await readFile(join(directory, `result${suffix}.json`), 'utf8'));
const path = `/iterations/${plan.experiment_id}/${plan.experiment_version}`;
const headers = { Authorization: `Bearer ${token}` };

assert.equal((await fetch(api + '/experiments')).status, 401);
assert.equal((await fetch(api.replace('/seed-7/', '/other-project/') + '/experiments', { headers })).status, 403);
const list = await fetch(api + '/experiments', { headers });
assert.equal(list.status, 200);
assert.equal(list.headers.get('cache-control'), 'no-store');
assert.deepEqual(await list.json(), [{
  experiment_id: 'aa', name: 'Synthetic A/A', current_version: 2, published_versions: [2, 1],
}]);

const response = await fetch(api + path, { headers });
assert.equal(response.status, 200);
const iteration = await response.json();

const expectedHistory = {
  1: [
    { action: 'iterations.publish', label: 'Published', actor: 'publisher' },
    { action: 'experiment.resume', label: 'Resumed', actor: 'operator' },
    { action: 'experiment.pause', label: 'Paused', actor: 'operator' },
  ],
  2: [{ action: 'iterations.publish', label: 'Published', actor: 'publisher' }],
};
const auditURL = version => `${api}/iterations/${plan.experiment_id}/${version}/audit`;
assert.equal((await fetch(auditURL(1))).status, 401);
assert.equal((await fetch(auditURL(1).replace('/seed-7/', '/other-project/'), { headers })).status, 403);
assert.equal((await fetch(auditURL(3), { headers })).status, 404);
const scopeAudit = await fetch(api + '/audit', { headers });
assert.equal(scopeAudit.status, 200);
const scopeRecords = await scopeAudit.json();
const auditRecords = {};
for (const [version, expected] of Object.entries(expectedHistory)) {
  const history = await fetch(auditURL(version), { headers });
  assert.equal(history.status, 200);
  assert.equal(history.headers.get('cache-control'), 'no-store');
  const records = await history.json();
  assert.deepEqual(records.map(({ action, actor_id, entity_id, version }) => ({ action, actor_id, entity_id, version })),
    expected.map(({ action, actor }) => ({ action, actor_id: actor, entity_id: plan.experiment_id, version: Number(version) })));
  assert.deepEqual(records, scopeRecords.filter(({ audit_id }) => records.some(record => record.audit_id === audit_id)));
  auditRecords[version] = records;
}

assert.equal((await fetch(api + path + '/preview')).status, 401);
assert.equal((await fetch(api.replace('/seed-7/', '/other-project/') + path + '/preview', { headers })).status, 403);
const analysis = await fetch(api + path + '/preview', { headers });
assert.equal(analysis.status, 200);
assert.equal(analysis.headers.get('cache-control'), 'no-store');
const preview = await analysis.json();
assert.deepEqual({ ...preview, evaluated_at: cli.evaluated_at }, cli);
assert.equal(cli.health.decision_grade, false);
assert.equal(cli.health.state, 'not_ready');
assert.ok(cli.health.reasons.includes('evidence_not_closed'));
assert.equal(cli.health.srm.state, 'pass');
assert.equal(cli.estimate.state, 'available');
assert.equal(cli.estimate.population, 'itt');
assert.equal(cli.projection_revision, projection.revision);
assert.equal(cli.projection_revision, refreshed ? 2 : 1);
assert.equal(cli.arms.reduce((sum, arm) => sum + arm.assigned, 0), refreshed ? 420 : 400);
assert.equal(cli.arms.reduce((sum, arm) => sum + arm.exposed, 0), refreshed ? 315 : 300);
const retained = projection.facts.filter(fact => fact.kind === 'exposure' && fact.state === 'valid' && fact.envelope.trace)
  .sort((a, b) => a.event_id < b.event_id ? -1 : 1);
const evidenceURL = api + path + '/evidence';
const evidenceResponse = await fetch(evidenceURL, { headers });
assert.equal(evidenceResponse.status, 200);
assert.equal(evidenceResponse.headers.get('cache-control'), 'no-store');
const evidence = await evidenceResponse.json();
assert.equal(evidence.projection_revision, projection.revision);
assert.deepEqual(evidence.exposure_traces, retained.slice(0, 50).map(fact => ({
  event_id: fact.event_id, variant_id: fact.variant_id, execution_id: fact.envelope.payload.execution_id, trace: fact.envelope.trace,
})));
for (const part of ['aa-synthetic', 'seed-7', 'qualification']) {
  assert.equal((await fetch(evidenceURL.replace(`/${part}/`, '/different/'), { headers })).status, 403);
}
assert.equal((await fetch(evidenceURL.replace('/aa/1/', '/aa/2/'), { headers })).status, 404);
const guardrail = evidence.guardrail_metrics[0];
assert.equal(guardrail.metric_id, 'guardrail');
assert.equal(guardrail.metric_version, 1);
for (const arm of guardrail.arms) {
  const units = projection.units.filter(unit => unit.variant_id === arm.variant_id);
  const measured = units.flatMap(unit => unit.measurements.filter(m => m.metric_id === 'guardrail' && m.state === 'observed'));
  assert.equal(arm.assigned, units.length);
  assert.equal(arm.observed, measured.length);
  assert.ok(arm.observed > 0 && arm.observed < arm.assigned);
  assert.equal(Number(arm.observed_mean.numerator) / Number(arm.observed_mean.denominator),
    measured.filter(m => m.boolean).length / measured.length);
}
const initialFile = join(directory, 'initial-preview.json');
if (refreshed) {
  const initial = JSON.parse(await readFile(initialFile, 'utf8'));
  assert.ok(Date.parse(preview.evaluated_at) > Date.parse(initial.evaluated_at));
  assert.equal(preview.plan_digest, initial.plan_digest);
  assert.notEqual(preview.projection_digest, initial.projection_digest);
} else {
  await writeFile(initialFile, JSON.stringify(preview));
}

const { send, attach, close } = launchChromium(executable, directory);
try {
  const { targetId } = await send('Target.createTarget', { url: `${origin}/experiments` });
  const page = await attach(targetId);
  async function checkAudit(version) {
    await waitFor(`Iteration ${version} audit history`, () => page("!document.querySelector('#iteration-audit-table').hidden"));
    const displayed = await page(`
      Array.from(document.querySelectorAll('#iteration-audit-rows tr'), row => ({
        label: row.cells[0].textContent,
        actor: row.cells[1].textContent,
        occurredAt: row.querySelector('time').dateTime,
        displayedTime: row.querySelector('time').textContent,
      }))
    `);
    assert.deepEqual(displayed, expectedHistory[version].map(({ label, actor }, index) => {
      const occurredAt = auditRecords[version][index].occurred_at;
      const displayedTime = new Date(occurredAt).toISOString().slice(0, -1).replace('T', ' ') + ' UTC';
      return { label, actor, occurredAt, displayedTime };
    }));
  }
  await waitFor('the overview form', () => page("document.readyState === 'complete' && Boolean(document.querySelector('#lookup'))"));
  await page(`
    (() => {
      const form = document.querySelector('#lookup');
      const inputs = ${JSON.stringify({
        organization: plan.scope.organization_id,
        project: plan.scope.project_id,
        environment: plan.scope.environment_id,
      })};
      for (const [field, value] of Object.entries(inputs)) form.elements.namedItem(field).value = value;
      document.querySelector('#read-token').value = ${JSON.stringify(token)};
      form.querySelector('button').click();
    })()
  `);

  await waitFor('the experiment list', () => page("!document.querySelector('#experiment-list').hidden"));
  assert.deepEqual(await page("Array.from(document.querySelector('#experiment-choice').options, option => option.text)"), [
    'Choose an experiment', 'Synthetic A/A (aa)',
  ]);
  await page(`
    (() => {
      const experiment = document.querySelector('#experiment-choice');
      experiment.value = 'aa';
      experiment.dispatchEvent(new Event('change'));
    })()
  `);
  await waitFor('the current iteration overview', () => page("!document.querySelector('#overview').hidden"));
  assert.deepEqual(await page("Array.from(document.querySelector('#iteration-choice').options, option => option.text)"), [
    'Iteration 2 (current)', 'Iteration 1',
  ]);
  assert.equal(await page("document.querySelector('#iteration-choice').value"), '2');
  assert.equal(await page("document.querySelector('#iteration-heading').textContent"), 'aa · Iteration 2');
  assert.equal(await page("document.querySelector('#readiness').textContent"), 'Analysis preview unavailable');
  assert.equal(await page("document.querySelector('#preview-source')?.hidden"), true);
  assert.equal(await page("document.querySelector('#analysis-details').hidden"), true);
  assert.match(await page("document.querySelector('#variants [data-variant=B]').innerText"), /identical v2/);
  await checkAudit(2);
  await page(`
    (() => {
      const iteration = document.querySelector('#iteration-choice');
      iteration.value = '1';
      iteration.dispatchEvent(new Event('change'));
    })()
  `);
  await waitFor('the historical iteration overview', () => page("!document.querySelector('#overview').hidden"));
  assert.equal(await page("document.querySelector('#iteration-heading').textContent"), 'aa · Iteration 1');
  await checkAudit(1);
  assert.equal(await page("document.querySelector('#readiness').textContent"), 'Provisional result');
  assert.match(await page("document.querySelector('#reasons').innerText"), /Evidence is still open/);
  assert.equal(await page("document.querySelector('#preview-source').hidden"), false);
  assert.equal(await page("document.querySelector('#preview-evaluated-at').dateTime"), preview.evaluated_at);
  assert.equal(await page("document.querySelector('#preview-evaluated-at').textContent"),
    `${preview.evaluated_at.slice(0, 19).replace('T', ' ')} UTC`);
  assert.equal(await page("document.querySelector('#preview-revision').textContent"), String(preview.projection_revision));
  assert.equal(await page("document.querySelector('#analysis-details').hidden"), false);
  await waitFor('guardrail metrics', () => page("!document.querySelector('#guardrail-table').hidden"));
  const guardrailRows = await page(`Array.from(document.querySelectorAll('#guardrail-rows tr'), row =>
    Array.from(row.cells, cell => cell.textContent))`);
  for (const [metric, variant, mean, coverage] of guardrailRows) {
    const arm = guardrail.arms.find(arm => arm.variant_id === variant);
    assert.equal(metric, 'Synthetic guardrail v1');
    assert.equal(coverage, `${arm.observed} / ${arm.assigned}`);
    assert.ok(Math.abs(parseFloat(mean) - 100 * Number(arm.observed_mean.numerator) / Number(arm.observed_mean.denominator)) < 0.0001);
  }
  await page("document.querySelector('#exposure-panel summary').click()");
  const link = await waitFor('the first exposure trace', () => page("document.querySelector('#exposure-list a')?.href"));
  const trace = retained[0].envelope.trace;
  assert.equal(new URL(link).pathname, `/trace/${trace.trace_id}`);
  assert.equal(new URL(link).searchParams.get('uiFind'), trace.span_id);
  await page("document.querySelector('#exposure-list a').click()", true);
  const tab = await waitFor('the exposure trace tab', async () => {
    const { targetInfos } = await send('Target.getTargets');
    return targetInfos.find(target => target.url === link);
  });
  const tracePage = await attach(tab.targetId);
  assert.equal(await waitFor('the exposure span', () => tracePage('document.body?.innerText')), `${trace.trace_id}/${trace.span_id}`);
  await page("document.querySelector('#more-exposures').click()");
  await waitFor('the next exposure page', () => page("document.querySelector('#exposure-list').children.length === 100"));
  assert.equal(await page("document.querySelector('#assignment-status').textContent"), 'No assignment imbalance detected');
  const displayedSRM = await page("document.querySelector('#assignment-statistic').textContent");
  const srmValues = /^p-value ([0-9.]+) · threshold ([0-9.]+)$/.exec(displayedSRM);
  assert.ok(srmValues);
  assert.ok(Math.abs(Number(srmValues[1]) - cli.health.srm.p_value) < 0.000001);
  assert.equal(Number(srmValues[2]), cli.health.srm.alpha);
  assert.equal(await page("document.querySelector('#metric-heading').textContent"), 'Primary metric preview');
  assert.equal(await page("document.querySelector('#metric-reference').textContent"), `${cli.metric_id} v${cli.metric_version}`);
  assert.equal(await page("document.querySelector('#effect-label').textContent"),
    `Candidate (${plan.candidate_variant}) minus control (${plan.control_variant})`);
  assert.equal(await page("document.querySelector('#interval-label').textContent"), `${cli.estimate.confidence * 100}% confidence interval`);
  const effect = 100 * Number(cli.estimate.difference.numerator) / Number(cli.estimate.difference.denominator);
  assert.notEqual(effect, 0);
  const displayedEffect = await page("document.querySelector('#metric-effect').textContent");
  assert.match(displayedEffect, /^-?[0-9.]+ percentage points$/);
  assert.ok(Math.abs(parseFloat(displayedEffect) - effect) < 0.0001);
  const displayedInterval = await page("document.querySelector('#metric-interval').textContent");
  assert.match(displayedInterval, /^-?[0-9.]+ to -?[0-9.]+ percentage points$/);
  const [lower, upper] = displayedInterval.split(' to ').map(parseFloat);
  assert.ok(Math.abs(lower - 100 * cli.estimate.lower) < 0.0001);
  assert.ok(Math.abs(upper - 100 * cli.estimate.upper) < 0.0001);
  assert.equal(await page("document.querySelector('#read-token').value"), '');
  assert.equal(await page(`location.href.includes(${JSON.stringify(token)})`), false);
  const rows = await page(`
    Array.from(document.querySelectorAll('#variants tr'), row => ({
      variant: row.dataset.variant,
      cells: Array.from(row.cells, cell => cell.textContent),
    }))
  `);
  assert.equal(rows.length, 2);
  assert.deepEqual(rows.map(row => row.variant).sort(), ['A', 'B']);
  for (const { variant, cells } of rows) {
    const pinned = iteration.variants.find(arm => arm.variant_id === variant);
    const count = cli.arms.find(arm => arm.variant_id === variant);
    const units = projection.units.filter(unit => unit.variant_id === variant);
    assert.equal(count.assigned, units.length);
    assert.equal(count.exposed, units.filter(unit => unit.exposure_event_ids.length > 0).length);
    assert.ok(count.exposed > 0 && count.exposed < count.assigned);
    assert.deepEqual(pinned.pipeline, { pipeline_id: 'identical', pipeline_version: 1 });
    assert.deepEqual(cells, [`${pinned.name} (${variant})`, 'identical v1', '50%', String(count.assigned), String(count.exposed)]);
  }
  await page(`
    (() => {
      const iteration = document.querySelector('#iteration-choice');
      iteration.value = '2';
      iteration.dispatchEvent(new Event('change'));
    })()
  `);
  await waitFor('the current iteration overview again', () => page("!document.querySelector('#overview').hidden"));
  assert.equal(await page("document.querySelector('#analysis-details').hidden"), true);
  assert.equal(await page("document.querySelector('#preview-source').hidden"), true);
  assert.equal(await page("document.querySelector('#exposure-panel').hidden"), true);
  await checkAudit(2);
} finally {
  await close();
}
