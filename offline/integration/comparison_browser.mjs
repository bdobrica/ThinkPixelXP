import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { basename, join } from 'node:path';
import { pathToFileURL } from 'node:url';

import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory, traceUI] = process.argv.slice(2);
const arms = ['control', 'candidate'];
const envelopes = await Promise.all(arms.map(async arm =>
  JSON.parse(await readFile(join(directory, arm + '.json'), 'utf8'))));
const payloads = envelopes.map(envelope => envelope.payload);
assert.deepEqual(payloads.map(payload => payload.target.pipeline), [
  { pipeline_id: 'support', pipeline_version: 1 },
  { pipeline_id: 'support', pipeline_version: 2 },
]);
const { send, attach, close } = launchChromium(executable, directory);
try {
  const { targetId } = await send('Target.createTarget', {
    url: pathToFileURL(join(directory, 'comparison.html')).href,
  });
  const page = await attach(targetId);
  await waitFor('the saved comparison', () => page("document.readyState === 'complete' && Boolean(document.querySelector('main table'))"));
  assert.equal(await page("document.querySelector('h1').textContent"), 'Offline A/B comparison');
  assert.ok((await page("document.querySelector('main').innerText")).includes(basename(directory)));
  const tables = await page(`
    Array.from(document.querySelectorAll('main table'), table => ({
      index: table.caption.textContent,
      rows: Array.from(table.rows, row => Array.from(row.cells, cell => cell.textContent)),
    }))
  `);
  assert.equal(tables.length, 1);
  assert.equal(tables[0].index, `Trial index ${payloads[0].target.trial_index}`);
  const version = (reference, kind) => `${reference[kind + '_id']} v${reference[kind + '_version']}`;
  assert.deepEqual(tables[0].rows, [
    ['Field', 'Control', 'Candidate'],
    ['Pipeline', ...payloads.map(payload => version(payload.target.pipeline, 'pipeline'))],
    ['Trial status', ...payloads.map(payload => payload.status === 'completed' ? 'Completed' : payload.status)],
    ['Evaluator', ...payloads.map(payload => version(payload.evaluator, 'evaluator'))],
    ['Score', ...payloads.map(payload => String(payload.score))],
    ['Runtime trace', ...arms.map(arm => traceUI ? `Open ${arm} trace` : 'Trace unavailable')],
  ]);

  for (const [index, arm] of arms.entries()) {
    const anchor = `document.querySelector('table tbody tr:last-child td:nth-of-type(${index + 1}) a')`;
    const href = await page(`${anchor}?.href`);
    if (!traceUI) {
      assert.equal(envelopes[index].trace, undefined);
      assert.equal(href, undefined);
      continue;
    }
    const { trace_id, span_id } = envelopes[index].trace;
    assert.ok(trace_id && span_id);
    assert.equal(href, `${traceUI}/trace/${trace_id}?uiFind=${span_id}`);
    await page(`${anchor}.click()`, true);
    const traceTab = await waitFor(`the ${arm} trace tab`, async () => {
      const { targetInfos } = await send('Target.getTargets');
      return targetInfos.find(target => target.url === href);
    });
    const tracePage = await attach(traceTab.targetId);
    const span = await waitFor(`the ${arm} span`, () => tracePage('document.body?.innerText'));
    assert.deepEqual(JSON.parse(span), {
      name: 'runtime.create_execution', trace_id, span_id, execution_id: payloads[index].target.execution_id,
    });
  }
} finally {
  await close();
}
