'use strict';

const form = document.querySelector('form');
const tokenInput = document.querySelector('#inspection-token');
const submit = form.querySelector('button');
const statusMessage = document.querySelector('#status');
const breaker = document.querySelector('#breaker');
const latestTrip = document.querySelector('#latest-trip');
const reasons = {
  max_cost_per_execution: 'Execution cost limit exceeded',
  max_tokens_per_execution: 'Execution token limit exceeded',
  max_agent_turns: 'Agent turn limit exceeded',
  max_tool_calls: 'Tool call limit exceeded',
  max_variant_spend_per_hour: 'Hourly variant spend limit exceeded',
};

function render(saved) {
  const trip = saved.latest_trip;
  const state = document.querySelector('#breaker-state');
  state.textContent = saved.paused ? 'Paused' : trip ? 'Resumed' : 'Active';
  state.classList.toggle('paused', saved.paused);
  const { organization_id, project_id, environment_id } = saved.scope;
  document.querySelector('#scope').textContent = `${organization_id} / ${project_id} / ${environment_id}`;
  document.querySelector('#experiment').textContent = `${saved.experiment_id} · Iteration ${saved.experiment_version}`;
  document.querySelector('#variant').textContent = saved.variant_id;
  if (trip) {
    document.querySelector('#trip-reason span').textContent = reasons[trip.reason] ?? '';
    document.querySelector('#trip-reason code').textContent = trip.reason;
    document.querySelector('#execution-id').textContent = trip.execution_id;
    document.querySelector('#trip-id').textContent = trip.event_id;
    const time = document.querySelector('#trip-time');
    time.dateTime = trip.occurred_at;
    time.textContent = trip.occurred_at.replace('T', ' ').replace(/Z$/, ' UTC');
  }
  document.querySelector('#no-trip').hidden = Boolean(trip);
  latestTrip.hidden = !trip;
  breaker.hidden = false;
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  const token = tokenInput.value.trim();
  tokenInput.value = '';
  breaker.hidden = true;
  if (!token) {
    statusMessage.textContent = 'Enter the inspection token for this breaker owner.';
    return;
  }
  submit.disabled = true;
  statusMessage.textContent = 'Checking status…';
  const unavailable = 'Circuit breaker status is unavailable. Try again.';
  try {
    const response = await fetch('/v1/breakers/status', {
      headers: { Authorization: `Bearer ${token}` },
      cache: 'no-store', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer',
    });
    if (!response.ok) {
      statusMessage.textContent = response.status === 401 ? 'Check the inspection token for this breaker owner.' : unavailable;
      return;
    }
    render(await response.json());
    statusMessage.textContent = '';
  } catch {
    statusMessage.textContent = unavailable;
  } finally {
    submit.disabled = false;
  }
});
