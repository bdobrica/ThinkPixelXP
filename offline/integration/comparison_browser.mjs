import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory] = process.argv.slice(2);
const arms = ['control', 'candidate'];
const payloads = await Promise.all(arms.map(async arm =>
  JSON.parse(await readFile(join(directory, arm + '.json'), 'utf8')).payload));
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
  assert.match(await page("document.querySelector('main').innerText"), /cost-compare-001/);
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
  ]);
} finally {
  await close();
}
