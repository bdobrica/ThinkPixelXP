const form = document.querySelector('#lookup');
const tokenField = document.querySelector('#read-token');
const button = form.querySelector('button');
const message = document.querySelector('#message');
const overview = document.querySelector('#overview');
const experimentList = document.querySelector('#experiment-list');
const experimentChoice = document.querySelector('#experiment-choice');
const iterationLabel = document.querySelector('#iteration-label');
const iterationChoice = document.querySelector('#iteration-choice');
const scopeFields = ['organization', 'project', 'environment'];
let session;
let iterationRequest;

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

function render(iteration, preview) {
  document.querySelector('#iteration-heading').textContent =
    `${iteration.experiment_id} · Iteration ${iteration.experiment_version}`;
  document.querySelector('#readiness').textContent = preview
    ? { ready: 'Result ready', not_ready: 'Result not ready', invalid: 'Evidence invalid' }[preview.health.state]
    : 'Analysis preview unavailable';
  document.querySelector('#reasons').replaceChildren(...(preview?.health.reasons ?? []).map(reason => {
    const item = document.createElement('li');
    item.textContent = reasons[reason] ?? reason;
    return item;
  }));
  document.querySelector('#variants').replaceChildren(...iteration.variants.map(variant => {
    const arm = preview?.arms.find(arm => arm.variant_id === variant.variant_id);
    const row = document.createElement('tr');
    row.dataset.variant = variant.variant_id;
    const label = document.createElement('th');
    label.scope = 'row';
    label.textContent = `${variant.name} (${variant.variant_id})`;
    row.append(label);
    row.insertCell().textContent = `${variant.pipeline.pipeline_id} v${variant.pipeline.pipeline_version}`;
    for (const count of [arm?.assigned, arm?.exposed]) {
      const cell = row.insertCell();
      cell.className = 'count';
      cell.textContent = count == null ? '—' : count.toLocaleString();
    }
    return row;
  }));
  overview.hidden = false;
}

async function openIteration() {
  iterationRequest?.abort();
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
    const analysis = await fetch(path + '/preview', options);
    const preview = analysis.ok ? await analysis.json() : null;
    if (request.signal.aborted) return;
    render(iteration, preview);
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
