import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { launchChromium, waitFor } from '../../tests/browser/chromium.mjs';

const [executable, directory, origin, inspectFile, state, expected] = process.argv.slice(2);
const token = (await readFile(inspectFile, 'utf8')).trim();
const trip = JSON.parse(expected);
const { send, attach, close } = launchChromium(executable, directory);
const url = `${origin}/breakers`;

try {
  const { targetId } = await send('Target.createTarget', { url });
  const page = await attach(targetId);
  await waitFor('the circuit breaker status form', () => page(`
    document.readyState === 'complete' && document.querySelector('#inspection-token')?.type === 'password'
  `));
  assert.equal(await page(`document.querySelector('h1').textContent`), 'Circuit breaker status');
  assert.ok(await page(`document.querySelector('#breaker').hidden`));
  await page(`
    document.querySelector('#inspection-token').value = ${JSON.stringify(token)};
    document.querySelector('button').click();
  `);
  await waitFor(`the breaker state ${state}`, () => page(`
    !document.querySelector('#breaker').hidden && document.querySelector('#breaker-state').textContent === ${JSON.stringify(state)}
  `));
  assert.equal(await page(`document.querySelector('#variant').textContent`), trip.variant_id);
  assert.equal(await page(`document.querySelector('#trip-id').textContent`), trip.event_id);
  assert.equal(await page(`document.querySelector('#trip-reason code').textContent`), trip.reason);
  assert.equal(await page(`document.querySelector('#execution-id').textContent`), trip.execution_id);
  assert.equal(await page(`document.querySelector('#trip-time').dateTime`), trip.occurred_at);
  assert.ok((await page(`document.querySelector('#trip-time').textContent`)).endsWith(' UTC'));
  assert.equal(await page(`document.querySelector('#inspection-token').value`), '');
  assert.equal(await page('location.href'), url);
} finally {
  await close();
}
