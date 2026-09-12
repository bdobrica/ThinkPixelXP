import { createHash, randomUUID } from 'node:crypto';

const units = ['request', 'user', 'session', 'workflow_instance'];
const purposes = ['production', 'shadow', 'offline', 'evaluation', 'replay'];
const scopeKeys = ['organization_id', 'project_id', 'environment_id'];
const copy = (v) => structuredClone(v);
function object(v, required, optional = []) {
  if (!v || typeof v !== 'object' || Array.isArray(v) ||
      required.some(k => !Object.hasOwn(v, k)) || Object.keys(v).some(k => !required.includes(k) && !optional.includes(k))) {
    throw new Error('invalid object fields');
  }
}
function id(v) {
  if (typeof v !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/.test(v) || v.includes('\n')) throw new Error('invalid ID');
}
function integer(v, low = 1, high = 2147483647) {
  if (!Number.isInteger(v) || v < low || v > high) throw new Error('invalid integer');
}
function string(v) {
  if (typeof v !== 'string' || !v.length || !v.isWellFormed()) throw new Error('invalid string');
}
function scope(v) { object(v, scopeKeys); scopeKeys.forEach(k => id(v[k])); return scopeKeys.map(k => v[k]); }
function subject(v) {
  object(v, ['unit', 'subject_id']);
  if (!units.includes(v.unit)) throw new Error('invalid randomization unit');
  id(v.subject_id);
}
function canonical(v) {
  if (Array.isArray(v)) return v.map(canonical);
  if (v && typeof v === 'object') return Object.fromEntries(Object.keys(v).sort().map(k => [k, canonical(v[k])]));
  return v;
}
const equal = (a, b) => JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));

export function validateSnapshot(s) {
  object(s, ['schema_version', 'algorithm', 'scope', 'snapshot_id', 'revision', 'experiments']);
  if (s.schema_version !== '1.0.0' || s.algorithm !== 'xp-sha256-v1') throw new Error('unsupported snapshot');
  scope(s.scope); id(s.snapshot_id); integer(s.revision);
  if (!Array.isArray(s.experiments)) throw new Error('invalid experiments');
  const seen = new Set();
  for (const e of s.experiments) {
    object(e, ['experiment_id', 'experiment_version', 'randomization_unit', 'eligibility', 'variants', 'state', 'traffic_basis_points']);
    id(e.experiment_id); integer(e.experiment_version); integer(e.traffic_basis_points, 0, 10000);
    if (seen.has(e.experiment_id) || !units.includes(e.randomization_unit) || !['running', 'paused'].includes(e.state)) throw new Error('invalid experiment');
    seen.add(e.experiment_id);
    object(e.eligibility, ['digest', 'media_type'], ['locator']);
    if (typeof e.eligibility.digest !== 'string' || !/^sha256:[0-9a-f]{64}$/.test(e.eligibility.digest) || e.eligibility.digest.includes('\n')) throw new Error('invalid digest');
    string(e.eligibility.media_type);
    if (Object.hasOwn(e.eligibility, 'locator')) string(e.eligibility.locator);
    if (!Array.isArray(e.variants) || e.variants.length !== 2) throw new Error('expected two variants');
    for (const v of e.variants) {
      object(v, ['variant_id', 'name', 'pipeline', 'allocation_weight']);
      id(v.variant_id); string(v.name); integer(v.allocation_weight, 1, 10000);
      object(v.pipeline, ['pipeline_id', 'pipeline_version']); id(v.pipeline.pipeline_id); integer(v.pipeline.pipeline_version);
    }
    if (e.variants[0].variant_id === e.variants[1].variant_id || e.variants.reduce((n, v) => n + v.allocation_weight, 0) !== 10000) throw new Error('invalid allocation');
  }
}

export function encodeFields(...fields) {
  return Buffer.concat(fields.flatMap(s => {
    const bytes = Buffer.from(s, 'utf8'), length = Buffer.alloc(4);
    length.writeUInt32BE(bytes.length); return [length, bytes];
  }));
}
const sha = (bytes) => createHash('sha256').update(bytes).digest();
export const bucket = (digest) => Math.floor(digest.readUInt32BE(0) * 10000 / 4294967296);
export function hashDetails(s, e, sub) {
  scope(s); id(e.experiment_id); integer(e.experiment_version); subject(sub);
  const saltInput = encodeFields('thinkpixel.xp.assignment.v1', ...scopeKeys.map(k => s[k]), e.experiment_id, String(e.experiment_version));
  const salt = sha(saltInput).toString('hex');
  const result = { salt_input_hex: saltInput.toString('hex'), salt };
  for (const domain of ['enrollment', 'variant']) {
    const input = encodeFields(domain, salt, sub.unit, sub.subject_id), digest = sha(input);
    result[domain + '_input_hex'] = input.toString('hex');
    result[domain + '_hash'] = digest.toString('hex'); result[domain + '_bucket'] = bucket(digest);
  }
  return result;
}
const sortedVariants = (vs) => [...vs].sort((a, b) => a.variant_id < b.variant_id ? -1 : a.variant_id > b.variant_id ? 1 : 0);
export function variantForBucket(vs, value) {
  integer(value, 0, 9999);
  let cumulative = 0;
  for (const v of sortedVariants(vs)) { cumulative += v.allocation_weight; if (value < cumulative) return copy(v); }
  throw new Error('invalid allocation');
}

export class MemoryAssignmentStore {
  #facts = new Map(); #pins = new Map(); #ids = new Set();
  resolve(s, e, sub, workflowId, create) {
    const prefix = scope(s);
    const key = JSON.stringify([...prefix, e.experiment_id, e.experiment_version, sub.unit, sub.subject_id]);
    const pinKey = JSON.stringify([...prefix, workflowId, e.experiment_id]);
    let assignment = workflowId ? this.#pins.get(pinKey) : undefined;
    if (assignment && !equal(assignment.subject, sub)) throw new Error('workflow subject mismatch');
    assignment ??= this.#facts.get(key);
    if (!assignment) {
      const result = create();
      if (result.status !== 'assigned') return result;
      assignment = copy(result.assignment);
      const idKey = JSON.stringify([...prefix, assignment.assignment_id]);
      if (this.#ids.has(idKey)) throw new Error('assignment ID reuse');
      this.#ids.add(idKey); this.#facts.set(key, assignment);
    }
    if (workflowId) this.#pins.set(pinKey, assignment);
    return { status: 'assigned', assignment: copy(assignment) };
  }
}

export class DecisionClient {
  #scope; #eligibility; #store; #clock; #id; #snapshot;
  #history = new Map(); #versions = new Map(); #snapshotIds = new Set();
  constructor(s, eligibility, { store = new MemoryAssignmentStore(), clock = () => new Date().toISOString(), idFactory = randomUUID } = {}) {
    scope(s); this.#scope = copy(s); this.#eligibility = eligibility; this.#store = store; this.#clock = clock; this.#id = idFactory;
  }
  refresh(candidate) {
    try {
      const s = copy(candidate); validateSnapshot(s);
      if (!equal(s.scope, this.#scope)) return false;
      if (this.#snapshot && s.revision <= this.#snapshot.revision) return equal(s, this.#snapshot);
      if (this.#snapshotIds.has(s.snapshot_id)) return false;
      const history = new Map(this.#history), versions = new Map(this.#versions);
      for (const e of s.experiments) {
        const identity = copy(e); delete identity.state; delete identity.traffic_basis_points;
        identity.variants = sortedVariants(identity.variants);
        const key = JSON.stringify([e.experiment_id, e.experiment_version]);
        if (e.experiment_version < (versions.get(e.experiment_id) ?? 0) || history.has(key) && !equal(history.get(key), identity)) return false;
        history.set(key, identity); versions.set(e.experiment_id, e.experiment_version);
      }
      this.#history = history; this.#versions = versions;
      this.#snapshotIds.add(s.snapshot_id); this.#snapshot = s; return true;
    } catch { return false; }
  }
  refreshFrom(loader) { try { return this.refresh(loader()); } catch { return false; } }
  decide(experimentId, sub, executionPurpose = 'production', workflowInstanceId = null) {
    id(experimentId); subject(sub); sub = copy(sub);
    if (!purposes.includes(executionPurpose)) throw new Error('invalid purpose');
    if (workflowInstanceId !== null) id(workflowInstanceId);
    if (sub.unit === 'workflow_instance' && workflowInstanceId !== sub.subject_id) throw new Error('workflow identity required');
    if (executionPurpose !== 'production') return { status: 'excluded_purpose' };
    const s = this.#snapshot;
    if (!s) return { status: 'no_config' };
    const e = s.experiments.find(e => e.experiment_id === experimentId);
    if (!e) return { status: 'not_configured' };
    if (e.state === 'paused') return { status: 'paused' };
    const create = () => {
      if (sub.unit !== e.randomization_unit) throw new Error('subject unit mismatch');
      let eligible;
      try {
        eligible = this.#eligibility(copy(e.eligibility), copy(sub));
        if (typeof eligible !== 'boolean') throw new Error('eligibility must return a boolean');
      } catch { return { status: 'eligibility_error' }; }
      if (!eligible) return { status: 'ineligible' };
      const details = hashDetails(this.#scope, e, sub);
      if (details.enrollment_bucket >= e.traffic_basis_points) return { status: 'not_enrolled' };
      const v = variantForBucket(e.variants, details.variant_bucket), aid = this.#id(), timestamp = this.#clock();
      id(aid);
      if (typeof timestamp !== 'string' || !/^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$/.test(timestamp) || timestamp.includes('\n') || !Number.isFinite(Date.parse(timestamp)) || new Date(timestamp).toISOString().slice(0, 10) !== timestamp.slice(0, 10)) throw new Error('invalid timestamp');
      return { status: 'assigned', assignment: {
        assignment_id: aid, experiment_id: experimentId, experiment_version: e.experiment_version,
        variant_id: v.variant_id, subject: sub, pipeline: v.pipeline,
        config_snapshot_id: s.snapshot_id, assigned_at: timestamp,
      } };
    };
    try { return this.#store.resolve(copy(this.#scope), copy(e), sub, workflowInstanceId, create); }
    catch { return { status: 'state_error' }; }
  }
}
