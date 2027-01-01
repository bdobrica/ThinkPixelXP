const form = document.querySelector('#lookup');
const tokenField = document.querySelector('#read-token');
const button = form.querySelector('button');
const message = document.querySelector('#message');
const overview = document.querySelector('#overview');
const fields = ['organization', 'project', 'environment', 'experiment', 'version'];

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
for (const field of fields) form.elements.namedItem(field).value = query.get(field) ?? '';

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

form.addEventListener('submit', async event => {
  event.preventDefault();
  const token = tokenField.value.trim();
  if (!token || button.disabled) return;
  tokenField.value = '';
  button.disabled = true;
  overview.hidden = true;
  message.textContent = 'Opening iteration…';

  const values = fields.map(field => form.elements.namedItem(field).value.trim());
  const [organization, project, environment, experiment, version] = values.map(encodeURIComponent);
  const scope = `/v1/organizations/${organization}/projects/${project}/environments/${environment}`;
  const path = `${scope}/iterations/${experiment}/${version}`;
  const options = { headers: { Authorization: `Bearer ${token}` }, credentials: 'omit', cache: 'no-store', redirect: 'error' };
  try {
    const response = await fetch(path, options);
    if (!response.ok) {
      message.textContent = {
        400: 'Check the scope, experiment ID, and iteration number.',
        401: 'Enter a valid read token.',
        403: 'This token cannot read the requested scope.',
        404: 'Published iteration not found.',
      }[response.status] ?? 'The control plane could not open this iteration.';
      return;
    }
    const iteration = await response.json();
    const analysis = await fetch(path + '/preview', options);
    render(iteration, analysis.ok ? await analysis.json() : null);
    message.textContent = analysis.ok || analysis.status === 404 ? '' :
      analysis.status === 409 ? 'The analysis preview does not match the published iteration.' :
        'The control plane could not load the analysis preview.';
    history.replaceState(null, '', '?' + new URLSearchParams(fields.map((field, index) => [field, values[index]])));
  } catch {
    message.textContent = 'Could not load the iteration. Try again.';
  } finally {
    button.disabled = false;
  }
});
