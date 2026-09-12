// Test-only batch adapter, never a network-facing SDK service.
import { readFileSync } from 'node:fs';
import { DecisionClient, MemoryAssignmentStore, hashDetails, bucket, variantForBucket } from '../sdk/node/thinkpixel-xp.mjs';

const input = JSON.parse(readFileSync(0, 'utf8'));
const store = new MemoryAssignmentStore();
let mode = 'true', counter = 0, client, last;
function reset() {
  client = new DecisionClient(input.scope, () => {
    if (mode === 'error') throw new Error('fixture');
    if (mode === 'nonboolean') return 'true';
    return mode === 'true';
  }, { store, clock: () => '2026-09-12T10:00:00Z', idFactory: () => 'assignment-' + ++counter });
}
reset();
const results = input.actions.map(a => {
  try {
    switch (a.op) {
      case 'refresh': return client.refresh(a.snapshot);
      case 'outage': return client.refreshFrom(() => { throw new Error('offline'); });
      case 'restart': reset(); return true;
      case 'eligibility': mode = a.mode; return true;
      case 'mutate': if (last?.assignment) last.assignment.variant_id = 'tampered'; return true;
      case 'decide': last = client.decide(a.experiment_id, a.subject, a.purpose ?? 'production', a.workflow_instance_id ?? null); return structuredClone(last);
      case 'hash': return hashDetails(a.scope, a.experiment, a.subject);
      case 'bucket': return bucket(Buffer.from(a.digest, 'hex'));
      case 'variant': return variantForBucket(a.variants, a.bucket).variant_id;
      default: throw new Error('unknown operation');
    }
  } catch { return { error: 'invalid_input' }; }
});
process.stdout.write(JSON.stringify(results));
