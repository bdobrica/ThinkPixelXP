import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

export async function waitFor(description, check) {
  const deadline = Date.now() + 5000;
  do {
    const result = await check();
    if (result) return result;
    await delay(50);
  } while (Date.now() < deadline);
  throw new Error(`Browser did not show ${description}`);
}

export function launchChromium(executable, directory) {
  const browser = spawn(executable, [
    '--headless', '--no-first-run', '--disable-dev-shm-usage', '--remote-debugging-pipe',
    '--disable-background-networking', '--disable-component-update', '--disable-sync', '--window-size=1280,900',
    `--user-data-dir=${join(directory, 'chromium')}`,
  ], { stdio: ['ignore', 'ignore', 'inherit', 'pipe', 'pipe'] });
  const pending = new Map();
  let messageID = 0;
  let incoming = '';
  browser.stdio[4].setEncoding('utf8').on('data', chunk => {
    incoming += chunk;
    const messages = incoming.split('\0');
    incoming = messages.pop();
    for (const raw of messages) {
      const message = JSON.parse(raw);
      const callback = pending.get(message.id);
      if (!callback) continue;
      pending.delete(message.id);
      if (message.error) callback.reject(new Error(message.error.message));
      else callback.resolve(message.result);
    }
  });
  browser.once('error', error => {
    for (const { reject } of pending.values()) reject(error);
  });
  browser.once('exit', code => {
    for (const { reject } of pending.values()) reject(new Error(`Chromium exited (${code})`));
  });

  function send(method, params, sessionId) {
    const id = ++messageID;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      browser.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + '\0', error => {
        if (error) reject(error);
      });
    });
  }

  async function attach(targetId) {
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    return async (expression, userGesture = false) => {
      const { result, exceptionDetails } = await send('Runtime.evaluate', { expression, returnByValue: true, userGesture }, sessionId);
      assert.ok(!exceptionDetails, `Browser evaluation failed: ${exceptionDetails?.text}`);
      return result.value;
    };
  }

  async function close() {
    if (browser.exitCode === null && browser.signalCode === null) {
      const closed = once(browser, 'exit');
      await send('Browser.close').catch(() => browser.kill());
      await closed;
    }
  }

  return { send, attach, close };
}
