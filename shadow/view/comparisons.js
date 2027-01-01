'use strict';

const form = document.querySelector('form');
const idInput = document.querySelector('#comparison-id');
const tokenInput = document.querySelector('#operator-token');
const submit = form.querySelector('button');
const status = document.querySelector('#status');
const comparison = document.querySelector('#comparison');
const armTemplate = document.querySelector('#arm-template');
const traceBase = document.querySelector('main').dataset.traceBase;

function label(value) {
  return value[0].toUpperCase() + value.slice(1).replaceAll('_', ' ');
}

function renderArm(name, arm) {
  const content = armTemplate.content.cloneNode(true);
  content.querySelector('.pipeline').textContent = `${arm.pipeline.pipeline_id} · v${arm.pipeline.pipeline_version}`;
  const outcome = content.querySelector('.outcome');
  outcome.textContent = label(arm.outcome);
  outcome.dataset.outcome = arm.outcome;
  content.querySelector('.cost').textContent = arm.cost ? `${arm.cost.micros} ${arm.cost.currency} micros` : 'Unavailable';
  content.querySelector('.latency').textContent = arm.duration_ms == null ? 'Unavailable' : `${arm.duration_ms} ms`;

  const trace = content.querySelector('.trace');
  const traceID = arm.trace?.trace_id;
  const spanID = arm.trace?.span_id;
  const hasSpan = /^[0-9a-f]{16}$/.test(spanID);
  if (!/^[0-9a-f]{32}$/.test(traceID)) {
    trace.textContent = 'Trace unavailable';
  } else if (traceBase) {
    const url = new URL(`${traceBase}/trace/${traceID}`);
    if (hasSpan) url.searchParams.set('uiFind', spanID);
    const link = document.createElement('a');
    link.href = url;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.textContent = `Open ${name} trace`;
    trace.append(link);
  } else {
    trace.textContent = hasSpan ? `Trace ID ${traceID} · Span ID ${spanID}` : `Trace ID ${traceID}`;
  }
  document.querySelector(`#${name} .arm-details`).replaceChildren(content);
}

const guardrailStages = {
  pre_request: 'Before request', pre_model: 'Before model', post_model: 'After model',
  pre_tool: 'Before tool', post_tool: 'After tool', pre_retrieval: 'Before retrieval',
  post_retrieval: 'After retrieval', ingestion: 'Ingestion',
};

function renderEvents(diagnostics) {
  const list = document.querySelector('#candidate-events');
  const note = document.querySelector('#event-note');
  list.replaceChildren();
  for (const event of diagnostics?.events ?? []) {
    let title, subject, detail;
    switch (event.kind) {
      case 'model_fallback':
        [title, subject, detail] = ['Model fallback', `${event.from_route} → ${event.to_route}`, label(event.reason)];
        break;
      case 'tool':
        [title, subject, detail] = ['Tool', event.tool_id, label(event.outcome)];
        break;
      case 'guardrail':
        [title, subject, detail] = ['Guardrail', event.policy_id, `${guardrailStages[event.stage]} · ${label(event.decision)}`];
        break;
      default:
        continue;
    }
    const item = document.createElement('li');
    const heading = document.createElement('strong');
    const context = document.createElement('span');
    const decision = document.createElement('span');
    heading.textContent = title;
    context.textContent = subject;
    decision.textContent = detail;
    item.append(heading, context, decision);
    list.append(item);
  }
  note.textContent = diagnostics?.truncated ? 'The runtime reported more events than it could include.' :
    diagnostics ? 'No candidate events were reported.' : 'Candidate diagnostics unavailable.';
  note.hidden = list.childElementCount > 0 && !diagnostics?.truncated;
}

const lookupErrors = {
  401: 'Enter the operator token for this deployment.',
  404: 'Comparison not found. Check the ID and deployment.',
  503: 'Comparison unavailable. If the candidate is still running, try again shortly.',
};

form.addEventListener('submit', async event => {
  event.preventDefault();
  const id = idInput.value.trim();
  const token = tokenInput.value.trim();
  tokenInput.value = '';
  comparison.hidden = true;
  if (!/^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/.test(id) || !token) {
    status.textContent = 'Enter a valid comparison ID and operator token.';
    return;
  }
  submit.disabled = true;
  status.textContent = 'Opening comparison…';
  const unavailable = 'Could not open the comparison. Try again.';
  try {
    const response = await fetch(`/v1/comparisons/${encodeURIComponent(id)}`, {
      headers: { Authorization: `Bearer ${token}` },
      cache: 'no-store', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer',
    });
    if (!response.ok) {
      status.textContent = lookupErrors[response.status] ?? unavailable;
      return;
    }
    const saved = await response.json();
    renderArm('control', saved.control);
    renderArm('candidate', saved.candidate);
    renderEvents(saved.candidate.diagnostics);
    comparison.hidden = false;
    status.textContent = `Saved comparison ${saved.comparison_id}`;
  } catch {
    status.textContent = unavailable;
  } finally {
    submit.disabled = false;
  }
});
