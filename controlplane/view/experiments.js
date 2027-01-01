const form = document.querySelector('#lookup');
const tokenField = document.querySelector('#read-token');
const button = form.querySelector('button');
const message = document.querySelector('#message');
const overview = document.querySelector('#overview');
const experimentList = document.querySelector('#experiment-list');
const experimentChoice = document.querySelector('#experiment-choice');
const iterationLabel = document.querySelector('#iteration-label');
const iterationChoice = document.querySelector('#iteration-choice');
const analysisDetails = document.querySelector('#analysis-details');
const executionPanel = document.querySelector('#serving-executions');
const executionHeading = document.querySelector('#serving-executions-heading');
const executionStatus = document.querySelector('#serving-executions-status');
const executionList = document.querySelector('#serving-execution-list');
const moreExecutions = document.querySelector('#more-executions');
const traceUI = document.querySelector('meta[name=trace-ui-url]').content.replace(/\/+$/, '');
const scopeFields = ['organization', 'project', 'environment'];
let session;
let iterationRequest;
let executionRequest;

const reasons = {
  horizon_open: 'The planned analysis time is still ahead.',
  evidence_not_closed: 'Evidence is still open. Completeness has not been verified.',
  assignment_pending: 'Some assignments are pending validation.',
  assignment_rejected: 'Some assignments were rejected.',
  evidence_pending: 'Some evidence is pending validation.',
  evidence_rejected: 'Some evidence was rejected.',
  measurement_pending: 'Some measurements are pending.',
  measurement_invalid: 'Some measurements are invalid.',
  missing_outcomes: 'Some subjects are missing outcomes.',
  unit_missing: 'Some assigned subjects are missing from the projection.',
  sample_ratio_mismatch: 'The assignment split failed the sample ratio check.',
  srm_insufficient_data: 'There are too few assignments for the sample ratio check.',
  insufficient_data: 'There are too few usable outcomes to estimate the result.',
  numeric_unavailable: 'The estimate exceeds the supported numerical range.',
  degenerate_variance: 'The data have too little variation to estimate an interval.',
};

const assignmentStatus = {
  pass: 'No assignment imbalance detected',
  fail: 'Assignment imbalance detected',
  insufficient_data: 'Too few assignments to check balance',
};
const auditActions = {
  'iterations.publish': 'Published',
  'experiment.resume': 'Resumed',
  'experiment.pause': 'Paused',
  'experiment.ramp': 'Traffic changed',
};
const percentage = new Intl.NumberFormat(undefined, { style: 'percent', maximumFractionDigits: 2 });
const decimal = new Intl.NumberFormat(undefined, { maximumSignificantDigits: 6 });
const milliseconds = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });
const scientific = new Intl.NumberFormat(undefined, { notation: 'scientific', maximumSignificantDigits: 6 });

const query = new URLSearchParams(location.search);
for (const field of scopeFields) form.elements.namedItem(field).value = query.get(field) ?? '';

function updateURL(experiment, version) {
  const params = new URLSearchParams(session.scope);
  if (experiment) params.set('experiment', experiment);
  if (version) params.set('version', version);
  history.replaceState(null, '', '?' + params);
}

function requestError(status, missing, fallback) {
  return {
    400: 'Check the organization, project, and environment IDs.',
    401: 'Enter a valid read token.',
    403: 'This token cannot read the requested scope.',
    404: missing,
  }[status] ?? fallback;
}

function formatNumber(value) {
  const magnitude = Math.abs(value);
  return (magnitude > 0 && (magnitude < 0.000001 || magnitude >= 1e9) ? scientific : decimal).format(value);
}

function formatDifference({ numerator, denominator }, binary) {
  const value = Number(numerator) / Number(denominator);
  if (Number.isFinite(value) && (value !== 0 || numerator === '0')) {
    return formatNumber(binary ? value * 100 : value);
  }
  // The wire result retains the exact fraction even outside floating-point range.
  const scaled = binary ? BigInt(numerator) * 100n : numerator;
  return `${scaled}/${denominator}`;
}

function renderAnalysis(preview) {
  analysisDetails.hidden = !preview;
  if (!preview) return;

  const { health, estimate, arms: [control, candidate] } = preview;
  const { srm } = health;
  document.querySelector('#assignment-status').textContent = assignmentStatus[srm.state];
  const statistic = document.querySelector('#assignment-statistic');
  statistic.hidden = srm.p_value == null;
  statistic.textContent = statistic.hidden ? '' :
    `p-value ${formatNumber(srm.p_value)} · threshold ${formatNumber(srm.alpha)}`;

  const binary = preview.metric_kind === 'binary';
  const units = binary ? ' percentage points' : '';
  const scale = binary ? 100 : 1;
  document.querySelector('#metric-heading').textContent = health.decision_grade ? 'Primary metric' : 'Primary metric preview';
  document.querySelector('#metric-reference').textContent = `${preview.metric_id} v${preview.metric_version}`;
  document.querySelector('#effect-label').textContent = `Candidate (${candidate.variant_id}) minus control (${control.variant_id})`;
  document.querySelector('#metric-effect').textContent = estimate.difference
    ? formatDifference(estimate.difference, binary) + units : 'Unavailable';
  document.querySelector('#interval-label').textContent = `${percentage.format(estimate.confidence)} confidence interval`;
  document.querySelector('#metric-interval').textContent = estimate.state === 'available'
    ? `${formatNumber(estimate.lower * scale)} to ${formatNumber(estimate.upper * scale)}${units}` : 'Unavailable';
  document.querySelector('#metric-population').hidden = estimate.population !== 'observed_only_diagnostic';
}

function servingRow(variant, values) {
  const row = document.createElement('tr');
  row.dataset.variant = variant.variant_id;
  const label = document.createElement('th');
  label.scope = 'row';
  label.textContent = `${variant.name} (${variant.variant_id})`;
  row.append(label);
  for (const value of values) {
    const cell = row.insertCell();
    cell.className = 'count';
    cell.textContent = value;
  }
  return row;
}

function hideExecutions() {
  executionRequest?.abort();
  executionPanel.hidden = true;
  executionList.replaceChildren();
  moreExecutions.hidden = true;
  moreExecutions.onclick = null;
}

function traceLink(trace, label) {
  if (!trace) return 'Trace unavailable';
  if (!traceUI) return trace.span_id ? `Trace ${trace.trace_id} · Span ${trace.span_id}` : `Trace ${trace.trace_id}`;
  const link = document.createElement('a');
  const url = new URL(`${traceUI}/trace/${encodeURIComponent(trace.trace_id)}`);
  if (trace.span_id) url.searchParams.set('uiFind', trace.span_id);
  link.href = url.href;
  link.target = '_blank';
  link.rel = 'noopener noreferrer';
  link.textContent = label;
  return link;
}

function executionItem({ execution_id, trace }) {
  const item = document.createElement('li');
  const id = document.createElement('code');
  id.textContent = execution_id;
  item.append(id, traceLink(trace, 'Open runtime trace'));
  return item;
}

function openExecutions(path, options, variant, outcome) {
  hideExecutions();
  const request = new AbortController();
  executionRequest = request;
  const label = outcome === 'completed' ? 'Completed' : 'Failed';
  executionHeading.textContent = `${label} executions · ${variant.name} (${variant.variant_id})`;
  executionPanel.hidden = false;
  executionHeading.focus();

  async function load(after) {
    const query = new URLSearchParams({ variant_id: variant.variant_id, outcome });
    if (after) query.set('after', after);
    moreExecutions.disabled = true;
    executionStatus.textContent = `Loading ${outcome} executions…`;
    try {
      const response = await fetch(`${path}/serving-executions?${query}`, { ...options, signal: request.signal });
      if (!response.ok) throw new Error('Execution lookup unavailable');
      const { schema_version, executions, next_after } = await response.json();
      if (schema_version !== '1.0.0') throw new Error('Unsupported execution page version');
      if (request.signal.aborted) return;
      executionList.append(...executions.map(executionItem));
      executionStatus.textContent = executionList.childElementCount ? '' : `No retained ${outcome} executions.`;
      moreExecutions.hidden = !next_after;
      moreExecutions.onclick = next_after ? () => load(next_after) : null;
    } catch {
      if (!request.signal.aborted) {
        executionStatus.textContent = `Could not load ${outcome} executions. Try again.`;
      }
    } finally {
      if (!request.signal.aborted) moreExecutions.disabled = false;
    }
  }

  return load();
}

function renderServing(variants, summary, path, options) {
  const hasOutcomes = summary?.schema_version === '1.2.0';
  document.querySelector('#serving-outcome-status').textContent = hasOutcomes
    ? 'Failure rate uses retained runtime outcomes.'
    : 'Serving outcomes are unavailable.';
  document.querySelector('#serving-outcome-table').hidden = !hasOutcomes;
  document.querySelector('#serving-outcome-arms').replaceChildren(...(hasOutcomes ? variants : []).map(variant => {
    const outcome = summary.outcomes?.find(arm => arm.variant_id === variant.variant_id);
    const completed = BigInt(outcome?.completed ?? 0);
    const failed = BigInt(outcome?.failed ?? 0);
    const total = completed + failed;
    const failedCount = failed.toLocaleString();
    const rate = total
      ? `${percentage.format(Number(failed) / Number(total))} (${failedCount} of ${total.toLocaleString()})`
      : '—';
    const row = servingRow(variant, [completed.toLocaleString(), failedCount, rate]);
    for (const [status, value, column] of [['completed', completed, 1], ['failed', failed, 2]]) {
      if (!value) continue;
      const cell = row.cells[column];
      const count = document.createElement('button');
      count.type = 'button';
      count.className = 'outcome-count';
      count.textContent = cell.textContent;
      count.setAttribute('aria-label', `Show ${status} executions for ${variant.name} (${variant.variant_id}), ${count.textContent}`);
      count.setAttribute('aria-controls', 'serving-executions');
      count.onclick = () => openExecutions(path, options, variant, status);
      cell.replaceChildren(count);
    }
    return row;
  }));

  document.querySelector('#serving-latency-status').textContent = summary
    ? 'Completed production executions with retained runtime measurements.'
    : 'Serving latency and cost are unavailable.';
  document.querySelector('#serving-latency-table').hidden = !summary;
  document.querySelector('#serving-latency-arms').replaceChildren(...(summary ? variants : []).map(variant => {
    const measurement = summary.arms.find(arm => arm.variant_id === variant.variant_id);
    const cost = measurement?.cost;
    return servingRow(variant, [
      measurement ? `${milliseconds.format(measurement.mean_duration_ms)} ms` : '—',
      BigInt(measurement?.measured_executions ?? 0).toLocaleString(),
      cost ? `${BigInt(cost.total_usd_micros).toLocaleString()} USD micros` : '—',
      BigInt(cost?.measured_executions ?? 0).toLocaleString(),
    ]);
  }));
}

async function loadAudit(path, options) {
  const status = document.querySelector('#iteration-audit-status');
  const table = document.querySelector('#iteration-audit-table');
  const rows = document.querySelector('#iteration-audit-rows');
  table.hidden = true;
  rows.replaceChildren();
  status.hidden = false;
  status.textContent = 'Loading audit history…';
  try {
    const response = await fetch(path + '/audit', options);
    if (!response.ok) throw new Error('Audit history unavailable');
    const records = await response.json();
    if (options.signal.aborted) return;
    for (const { action, actor_id, occurred_at } of records) {
      const row = rows.insertRow();
      row.insertCell().textContent = auditActions[action] ?? action;
      row.insertCell().textContent = actor_id;
      const timestamp = document.createElement('time');
      timestamp.dateTime = occurred_at;
      timestamp.textContent = `${new Date(occurred_at).toISOString().slice(0, -1).replace('T', ' ')} UTC`;
      row.insertCell().append(timestamp);
    }
    table.hidden = records.length === 0;
    status.hidden = !table.hidden;
    status.textContent = table.hidden ? 'No audit events for this iteration.' : '';
  } catch {
    if (!options.signal.aborted) status.textContent = 'Could not load audit history. Reload to try again.';
  }
}

function loadEvidence(path, options, iteration, hasPreview) {
  const guardrails = document.querySelector('#guardrail-panel');
  const guardrailStatus = document.querySelector('#guardrail-status');
  const table = document.querySelector('#guardrail-table');
  const rows = document.querySelector('#guardrail-rows');
  const exposures = document.querySelector('#exposure-panel');
  const exposureStatus = document.querySelector('#exposure-status');
  const list = document.querySelector('#exposure-list');
  const more = document.querySelector('#more-exposures');
  guardrails.hidden = !iteration.guardrail_metrics.length;
  table.hidden = true;
  rows.replaceChildren();
  exposures.hidden = !hasPreview;
  exposures.open = false;
  list.replaceChildren();
  more.hidden = true;
  more.onclick = null;
  if (!hasPreview) {
    guardrailStatus.textContent = 'Retained guardrail measurements are unavailable.';
    return;
  }
  guardrailStatus.textContent = 'Loading guardrail measurements…';

  async function load(after) {
    more.disabled = true;
    exposureStatus.textContent = 'Loading exposure traces…';
    try {
      const suffix = after ? `?${new URLSearchParams({ after })}` : '';
      const response = await fetch(`${path}/evidence${suffix}`, options);
      if (!response.ok) throw new Error('Evidence unavailable');
      const evidence = await response.json();
      if (evidence.schema_version !== '1.0.0') throw new Error('Unsupported evidence version');
      if (options.signal.aborted) return;
      if (!after) {
        for (const metric of evidence.guardrail_metrics) {
          for (const arm of metric.arms) {
            const row = rows.insertRow();
            const label = document.createElement('th');
            label.scope = 'row';
            label.textContent = `${metric.name} v${metric.metric_version}`;
            row.append(label);
            row.insertCell().textContent = arm.variant_id;
            const binary = metric.kind === 'binary';
            row.insertCell().textContent = arm.observed_mean
              ? formatDifference(arm.observed_mean, binary) + (binary ? '%' : '')
              : '—';
            row.insertCell().textContent = `${arm.observed} / ${arm.assigned}`;
          }
        }
        guardrailStatus.textContent = 'Descriptive measurements for retained assignments. Missing and imputed values are excluded from the mean.';
        table.hidden = !rows.childElementCount;
      }
      for (const { event_id, variant_id, execution_id, trace } of evidence.exposure_traces) {
        const item = document.createElement('li');
        const label = document.createElement('code');
        label.textContent = `${event_id} · ${variant_id} · ${execution_id}`;
        item.append(label, ' ', traceLink(trace, 'Open exposure trace'));
        list.append(item);
      }
      exposureStatus.textContent = list.childElementCount ? '' : 'No trace links were retained for this iteration.';
      more.hidden = !evidence.next_after;
      more.onclick = evidence.next_after ? () => load(evidence.next_after) : null;
    } catch {
      if (!options.signal.aborted) {
        if (!after) guardrailStatus.textContent = 'Could not load guardrail measurements.';
        exposureStatus.textContent = 'Could not load exposure traces. Try again.';
      }
    } finally {
      if (!options.signal.aborted) more.disabled = false;
    }
  }

  return load();
}

function render(iteration, preview, latency, path, options) {
  document.querySelector('#iteration-heading').textContent =
    `${iteration.experiment_id} · Iteration ${iteration.experiment_version}`;
  document.querySelector('#readiness').textContent = preview
    ? { ready: 'Result ready', not_ready: 'Provisional result', invalid: 'Evidence invalid' }[preview.health.state]
    : 'Analysis preview unavailable';
  document.querySelector('#reasons').replaceChildren(...(preview?.health.reasons ?? []).map(reason => {
    const item = document.createElement('li');
    item.textContent = reasons[reason] ?? reason;
    return item;
  }));
  document.querySelector('#preview-source').hidden = !preview;
  const computed = document.querySelector('#preview-evaluated-at');
  const evaluatedAt = preview?.evaluated_at ?? '';
  computed.dateTime = evaluatedAt;
  computed.textContent = evaluatedAt ? `${evaluatedAt.slice(0, 19).replace('T', ' ')} UTC` : '';
  document.querySelector('#preview-revision').textContent = preview?.projection_revision ?? '';
  renderAnalysis(preview);
  document.querySelector('#variants').replaceChildren(...iteration.variants.map(variant => {
    const arm = preview?.arms.find(arm => arm.variant_id === variant.variant_id);
    const row = document.createElement('tr');
    row.dataset.variant = variant.variant_id;
    const label = document.createElement('th');
    label.scope = 'row';
    label.textContent = `${variant.name} (${variant.variant_id})`;
    row.append(label);
    row.insertCell().textContent = `${variant.pipeline.pipeline_id} v${variant.pipeline.pipeline_version}`;
    const planned = row.insertCell();
    planned.className = 'count';
    planned.textContent = percentage.format(variant.allocation_weight / 10000);
    for (const count of [arm?.assigned, arm?.exposed]) {
      const cell = row.insertCell();
      cell.className = 'count';
      cell.textContent = count == null ? '—' : count.toLocaleString();
    }
    return row;
  }));
  renderServing(iteration.variants, latency, path, options);
  overview.hidden = false;
}

async function openIteration() {
  iterationRequest?.abort();
  hideExecutions();
  overview.hidden = true;
  const experiment = experimentChoice.value;
  const version = iterationChoice.value;
  updateURL(experiment, version);
  if (!version) return;

  const request = new AbortController();
  iterationRequest = request;
  const path = `${session.path}/iterations/${encodeURIComponent(experiment)}/${encodeURIComponent(version)}`;
  const options = { ...session.options, signal: request.signal };
  message.textContent = 'Opening iteration…';
  try {
    const response = await fetch(path, options);
    if (!response.ok) {
      message.textContent = requestError(response.status, 'Published iteration not found.', 'Could not open this iteration.');
      return;
    }
    const iteration = await response.json();
    const [analysis, latency] = await Promise.all([
      fetch(path + '/preview', options),
      fetch(path + '/serving-latency?schema_version=1.2.0', options).then(async response => response.ok
        ? JSON.parse(await response.text(), (key, value, context) =>
          ['measured_executions', 'completed', 'failed'].includes(key) ? context?.source ?? value : value)
        : null).catch(() => null),
    ]);
    // Keep the 64-bit ledger revision as text when the parser provides its source.
    const preview = analysis.ok ? JSON.parse(await analysis.text(), (key, value, context) =>
      key === 'projection_revision' ? context?.source ?? value : value) : null;
    if (request.signal.aborted) return;
    render(iteration, preview, ['1.0.0', '1.1.0', '1.2.0'].includes(latency?.schema_version) ? latency : null, path, options);
    loadAudit(path, options);
    loadEvidence(path, options, iteration, Boolean(preview));
    message.textContent = analysis.ok || analysis.status === 404 ? '' :
      analysis.status === 409 ? 'The analysis preview does not match the published iteration.' :
        requestError(analysis.status, '', 'Could not load the analysis preview.');
  } catch {
    if (!request.signal.aborted) message.textContent = 'Could not load the iteration. Try again.';
  }
}

function chooseExperiment(version) {
  const experiment = session.experiments.find(item => item.experiment_id === experimentChoice.value);
  iterationChoice.replaceChildren();
  for (const published of experiment?.published_versions ?? []) {
    const label = published === experiment.current_version ? `Iteration ${published} (current)` : `Iteration ${published}`;
    iterationChoice.append(new Option(label, published));
  }
  iterationLabel.hidden = !iterationChoice.length;
  iterationChoice.value = version ?? experiment?.current_version ?? '';
  message.textContent = experiment && iterationLabel.hidden ? 'This experiment has no published iterations.' :
    version && !iterationChoice.value ? 'Published iteration not found. Choose an iteration.' : '';
  return openIteration();
}

experimentChoice.addEventListener('change', () => chooseExperiment());
iterationChoice.addEventListener('change', openIteration);

form.addEventListener('submit', async event => {
  event.preventDefault();
  const token = tokenField.value.trim();
  if (!token || button.disabled) return;
  tokenField.value = '';
  button.disabled = true;
  iterationRequest?.abort();
  hideExecutions();
  session = null;
  experimentList.hidden = true;
  overview.hidden = true;
  message.textContent = 'Loading experiments…';

  const scope = Object.fromEntries(scopeFields.map(field => [field, form.elements.namedItem(field).value.trim()]));
  const [organization, project, environment] = scopeFields.map(field => encodeURIComponent(scope[field]));
  const path = `/v1/organizations/${organization}/projects/${project}/environments/${environment}`;
  const options = { headers: { Authorization: `Bearer ${token}` }, credentials: 'omit', cache: 'no-store', redirect: 'error' };
  try {
    const response = await fetch(path + '/experiments', options);
    if (!response.ok) {
      message.textContent = requestError(response.status, 'Scope not found.', 'Could not load experiments.');
      return;
    }
    const experiments = await response.json();
    session = { scope, path, options, experiments };
    const selection = new URLSearchParams(location.search);
    const sameScope = scopeFields.every(field => selection.get(field) === scope[field]);
    const requested = sameScope ? selection.get('experiment') : null;
    if (experiments.length === 0) {
      updateURL();
      message.textContent = 'No experiments have been published in this scope.';
      return;
    }
    experimentChoice.replaceChildren(new Option('Choose an experiment', ''));
    for (const { experiment_id, name } of experiments) {
      experimentChoice.append(new Option(`${name} (${experiment_id})`, experiment_id));
    }
    experimentChoice.value = requested ?? '';
    experimentList.hidden = false;
    const found = experimentChoice.value !== '';
    await chooseExperiment(found ? selection.get('version') : null);
    if (requested && !found) message.textContent = 'Experiment not found. Choose an experiment.';
  } catch {
    message.textContent = 'Could not load experiments. Try again.';
  } finally {
    button.disabled = false;
  }
});
