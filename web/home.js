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
const playing = () => !paused;
const hero = mountField(document.querySelector('#hero-field'), false, playing);
const room = mountField(document.querySelector('#room-field'), true, playing);
const motion = document.querySelector('.motion');
function updateMotion() {
  const action = paused ? '播放所有動畫' : '暫停所有動畫';
  motion.title = action;
  motion.setAttribute('aria-label', action);
  motion.firstElementChild.textContent = paused ? '▷' : 'Ⅱ';
  hero.reset();
  room.reset();
}
motion.addEventListener('click', () => { paused = !paused; updateMotion(); });
preference.addEventListener('change', event => { paused = event.matches; updateMotion(); });
updateMotion();
motion.hidden = false;

const scenarios = document.querySelector('.scenarios');
const controls = document.querySelector('.demo-controls');
const previous = document.querySelector('#previous');
const next = document.querySelector('#next');
const choices = document.querySelector('.approval-choices');
const diagram = document.querySelector('.room-field');
const status = document.querySelector('.turn-status');
const sequence = document.querySelector('.sequence');
const laneHeads = sequence.querySelector('.lane-heads');
const sequenceRows = sequence.querySelector('.sequence-rows');
let scenario;
let position = 0;
let branch;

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

function showTurn() {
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
  previous.disabled = position === 0;
  next.textContent = position === path.length - 1 ? '重新播放 ↺' : '下一則 →';
  const focused = document.activeElement;
  choices.hidden = !deciding;
  next.hidden = deciding;
  if (deciding && focused === next) choices.querySelector('button').focus({preventScroll: true});
  if (!deciding && choices.contains(focused)) next.focus({preventScroll: true});
  const thread = scenario.querySelector('.thread');
  thread.scrollTop = thread.scrollHeight;
  for (const button of sequenceRows.children) {
    button.setAttribute('aria-current', Number(button.dataset.index) === position ? 'step' : 'false');
  }
}

function selectScenario() {
  scenario = document.getElementById('demo-' + scenarios.querySelector(':checked').value);
  for (const item of document.querySelectorAll('.scenario')) item.hidden = item !== scenario;
  scenario.querySelectorAll('details[open]').forEach(detail => { detail.open = false; });
  branch = null;
  position = 0;
  buildSequence();
  showTurn();
}

previous.addEventListener('click', () => {
  position--;
  if (branch && position <= 1) {
    branch = null;
    buildSequence();
  }
  showTurn();
  if (previous.disabled) next.focus({preventScroll: true});
});
next.addEventListener('click', () => {
  if (position === visiblePath().length - 1) return selectScenario();
  position++;
  showTurn();
});
choices.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  branch = button.value;
  buildSequence();
  position++;
  showTurn();
});
sequenceRows.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  position = Number(button.dataset.index);
  if (branch && position <= 1) {
    branch = null;
    buildSequence();
    sequenceRows.children[position].focus({preventScroll: true});
  }
  showTurn();
});
scenarios.addEventListener('change', selectScenario);
document.querySelector('.room-demo').classList.add('interactive');
selectScenario();
scenarios.hidden = false;
controls.hidden = false;
sequence.hidden = false;
