import { mountField } from './field.js';

const command = document.querySelector('#install-command');
const copyButton = document.querySelector('#copy-command');
const copyStatus = document.querySelector('.copy-status');
let feedbackTimer;
async function copyCommand() {
  clearTimeout(feedbackTimer);
  try {
    await navigator.clipboard.writeText(command.textContent);
    copyStatus.textContent = '已複製，可以貼到終端機。';
    feedbackTimer = setTimeout(() => { copyStatus.textContent = ''; }, 4000);
  } catch {
    const range = document.createRange();
    range.selectNodeContents(command);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    copyStatus.textContent = '已選取指令，請用裝置的複製功能。';
  }
}
copyButton.addEventListener('click', copyCommand);
copyButton.hidden = false;

const preference = matchMedia('(prefers-reduced-motion: reduce)');
let paused = preference.matches;
let demoPaused = paused;
const playing = () => !paused;
const hero = mountField(document.querySelector('#hero-field'), false, playing);
const room = mountField(document.querySelector('#room-field'), true, () => !demoPaused && !preference.matches);
const motion = document.querySelector('.motion');
function updateMotion() {
  const action = paused ? '播放所有動畫' : '暫停所有動畫';
  motion.title = action;
  motion.setAttribute('aria-label', action);
  motion.firstElementChild.textContent = paused ? '▷' : 'Ⅱ';
  refreshPlayback();
  hero.reset();
  room.reset();
}
motion.addEventListener('click', () => {
  paused = !paused;
  demoPaused = paused;
  updateMotion();
});
preference.addEventListener('change', event => {
  paused = event.matches;
  selectScenario();
  updateMotion();
});

const scenarios = document.querySelector('.scenarios');
const controls = document.querySelector('.demo-controls');
const playback = document.querySelector('#playback');
const choices = document.querySelector('.approval-choices');
const diagram = document.querySelector('.room-field');
const status = document.querySelector('.turn-status');
const sequence = document.querySelector('.sequence');
const laneHeads = sequence.querySelector('.lane-heads');
const sequenceRows = sequence.querySelector('.sequence-rows');
let scenario;
let position = 0;
let branch;
let inView = false;
let turnTimer;

const viewport = new IntersectionObserver(([entry]) => {
  if (entry.target !== scenario.querySelector('.thread')) return;
  inView = entry.intersectionRatio >= .4;
  refreshPlayback();
}, { threshold: .4 });

const sender = turn => turn.querySelector('.sender strong').textContent;
// A turn that names several agents lists each of them in its own span.
const recipients = turn => Array.from(turn.querySelectorAll('.sender span'), span => span.textContent);

function visiblePath() {
  return Array.from(scenario.querySelectorAll('li')).filter(turn =>
    !turn.dataset.branch || turn.dataset.branch === branch);
}

// Place the start and end of each arrow at the centre of its participant's lane.
function buildSequence() {
  const turns = visiblePath();
  const people = [...new Set(turns.flatMap(turn => [sender(turn), ...recipients(turn)]))];
  laneHeads.replaceChildren();
  sequenceRows.replaceChildren();
  for (const name of people) {
    const head = document.createElement('span');
    // Four lanes are too narrow for the full names on a phone.
    head.textContent = people.length > 3 ? name.replace(/助理$/, '') : name;
    laneHeads.append(head);
  }
  turns.forEach((turn, index) => {
    const from = sender(turn);
    const to = recipients(turn);
    const start = people.indexOf(from);
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.index = index;
    button.setAttribute('aria-label', '第 ' + (index + 1) + ' 則，' + from + ' 給 ' + to.join('、') + '，' + turn.dataset.phase);
    const label = document.createElement('span');
    label.textContent = turn.dataset.phase;
    const track = document.createElement('span');
    track.className = 'track';
    for (const name of to) {
      const end = people.indexOf(name);
      const arrow = document.createElement('i');
      arrow.className = end < start ? 'backward' : 'forward';
      arrow.style.left = (100 * (Math.min(start, end) + .5) / people.length) + '%';
      arrow.style.width = (100 * Math.abs(end - start) / people.length) + '%';
      track.append(arrow);
    }
    button.append(label, track);
    sequenceRows.append(button);
  });
}

function refreshPlayback() {
  clearTimeout(turnTimer);
  const path = visiblePath();
  const finished = position === path.length - 1;
  if (finished) playback.textContent = '重新播放 ↺';
  else playback.textContent = demoPaused ? '繼續播放' : '暫停播放';

  if (demoPaused || finished || !inView || document.hidden) return;
  const message = path[position].querySelector('.bubble > p').textContent;
  const delay = Math.max(2600, 1000 + message.length * 75);
  turnTimer = setTimeout(() => {
    position++;
    showTurn(true);
  }, delay);
}

function showTurn(animate = false) {
  const path = visiblePath();
  const current = path[position];
  const delivered = path.slice(0, position + 1);
  for (const turn of scenario.querySelectorAll('li')) {
    turn.hidden = !delivered.includes(turn);
    turn.classList.toggle('current', turn === current);
    if (turn.hidden) turn.querySelector('details')?.removeAttribute('open');
  }
  const route = Number(current.dataset.route);
  const from = sender(current);
  const to = recipients(current).join('、');
  const reverse = route >= 2;
  document.querySelector('#left-role').textContent = reverse ? to : from;
  document.querySelector('#right-role').textContent = reverse ? from : to;
  document.querySelector('#direction').textContent = reverse ? '←' : '→';
  diagram.dataset.stage = route;
  room.setStage(route);

  const deciding = scenario.id === 'demo-approval' && position === 1;
  status.textContent = '第 ' + (position + 1) + ' 則 · ' + current.dataset.phase + '｜' + from + ' → ' + to;
  const choiceFocused = choices.contains(document.activeElement);
  choices.hidden = !deciding;
  if (!deciding && choiceFocused) playback.focus({preventScroll: true});
  const thread = scenario.querySelector('.thread');
  const reveal = animate && !demoPaused && !preference.matches;
  thread.scrollTo({top: thread.scrollHeight, behavior: reveal ? 'smooth' : 'auto'});
  if (reveal) {
    current.animate([
      {opacity: 0, transform: 'translateY(.5rem)'},
      {opacity: 1, transform: 'translateY(0)'},
    ], {duration: 320, easing: 'ease-out'});
  }
  for (const button of sequenceRows.children) {
    button.setAttribute('aria-current', Number(button.dataset.index) === position ? 'step' : 'false');
  }
  refreshPlayback();
}

function selectScenario(replay = false) {
  demoPaused = replay ? false : paused;
  scenario = document.getElementById('demo-' + scenarios.querySelector(':checked').value);
  for (const item of document.querySelectorAll('.scenario')) item.hidden = item !== scenario;
  scenario.querySelectorAll('details[open]').forEach(detail => { detail.open = false; });
  branch = 'yes';
  // With reduced motion the complete transcript is immediately available.
  position = preference.matches && demoPaused ? visiblePath().length - 1 : 0;
  inView = false;
  viewport.disconnect();
  const thread = scenario.querySelector('.thread');
  viewport.observe(thread);
  buildSequence();
  showTurn();
  thread.scrollTop = 0;
}

playback.addEventListener('click', () => {
  if (position === visiblePath().length - 1) {
    selectScenario(true);
  } else {
    demoPaused = !demoPaused;
  }
  refreshPlayback();
  room.reset();
});
choices.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  branch = button.value;
  buildSequence();
  position++;
  showTurn(true);
});
sequenceRows.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  demoPaused = true;
  position = Number(button.dataset.index);
  showTurn();
});
document.querySelector('.room-log').addEventListener('toggle', event => {
  if (event.target.matches('details[open]') && !demoPaused) {
    demoPaused = true;
    refreshPlayback();
    room.reset();
  }
}, true);
document.addEventListener('visibilitychange', refreshPlayback);
scenarios.addEventListener('change', () => selectScenario());
document.querySelector('.room-demo').classList.add('interactive');
selectScenario();
updateMotion();
motion.hidden = false;
scenarios.hidden = false;
controls.hidden = false;
sequence.hidden = false;
