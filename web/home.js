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
const demo = document.querySelector('.room-demo');
const task = document.querySelector('#task');
const taskList = document.querySelector('.task-list');
const playback = document.querySelector('#playback');
const choices = document.querySelector('.approval-choices');
const sequence = document.querySelector('.sequence');
const status = document.querySelector('.turn-status');
const typing = document.createElement('li');
const typingText = document.createElement('span');
typing.className = 'typing';
typing.setAttribute('aria-hidden', 'true');
typing.append(document.createElement('i'), typingText);

const sender = turn => turn.querySelector('.sender strong').textContent;
const recipients = turn => [...turn.querySelectorAll('.sender span')].map(span => span.textContent);
let scenario, thread, turns;
let position = 0;
let paused = preference.matches;
let inView = false;
let timer;

function avatar(index) {
  const icon = document.createElement('span');
  icon.className = 'avatar person-' + index;
  icon.setAttribute('aria-hidden', 'true');
  return icon;
}

for (const option of task.options) {
  const article = document.getElementById('demo-' + option.value);
  const messages = [...article.querySelectorAll('li')];
  const people = [...new Set(messages.flatMap(turn => [sender(turn), ...recipients(turn)]))];
  article.querySelector('.members').append(...people.map((_, index) => avatar(index)));
  for (const turn of messages) {
    turn.prepend(avatar(people.indexOf(sender(turn))));
    const agents = recipients(turn).filter(name => name !== '你');
    if (agents.length) {
      const seen = document.createElement('small');
      seen.className = 'reaction';
      seen.textContent = '👀 ' + agents.join('、') + '已收到';
      const bubble = turn.querySelector('.bubble');
      bubble.insertBefore(seen, bubble.querySelector('.verified'));
    }
  }

  const button = document.createElement('button');
  button.type = 'button';
  button.value = option.value;
  const label = document.createElement('span');
  const name = document.createElement('b');
  const subject = document.createElement('small');
  name.textContent = option.textContent;
  subject.textContent = article.querySelector('h3').textContent;
  label.append(name, subject);
  button.append(label);
  taskList.append(button);
}

function buildSequence(branch) {
  turns = [...thread.querySelectorAll('li[data-phase]')].filter(turn =>
    !turn.dataset.branch || turn.dataset.branch === branch);
  sequence.replaceChildren(...turns.map((turn, index) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.value = index;
    button.title = '第 ' + (index + 1) + ' 則 · ' + turn.dataset.phase;
    button.setAttribute('aria-label', button.title + '，' + sender(turn) + '給' + recipients(turn).join('、'));
    return button;
  }));
}

function refreshPlayback() {
  clearTimeout(timer);
  const next = turns[position + 1];
  playback.textContent = next ? (paused ? '繼續播放' : '暫停播放') : '重新播放';
  typing.hidden = !next || paused || !inView || document.hidden;
  if (typing.hidden) return;
  typingText.textContent = sender(next) + '正在輸入…';
  const message = turns[position].querySelector('.bubble > p').textContent;
  timer = setTimeout(() => {
    position++;
    showTurn(true);
  }, Math.max(2400, 800 + message.length * 68));
}

function showTurn(animate = false) {
  const current = turns[position];
  const delivered = turns.slice(0, position + 1);
  for (const turn of thread.querySelectorAll('li[data-phase]')) {
    turn.hidden = !delivered.includes(turn);
    if (turn.hidden) turn.querySelector('details')?.removeAttribute('open');
  }
  for (const button of sequence.children) {
    button.setAttribute('aria-current', Number(button.value) === position ? 'step' : 'false');
  }
  status.textContent = (position + 1) + ' / ' + turns.length;
  const choiceFocused = choices.contains(document.activeElement);
  choices.hidden = scenario.id !== 'demo-approval' || position !== 1;
  if (choiceFocused && choices.hidden) playback.focus({preventScroll: true});
  const verified = thread.querySelector('.verified');
  if (verified) verified.hidden = position !== turns.length - 1;
  refreshPlayback();
  const reveal = animate && !preference.matches;
  thread.scrollTo({top: thread.scrollHeight, behavior: reveal ? 'smooth' : 'instant'});
  if (reveal) {
    current.animate([{opacity: 0, transform: 'translateY(.5rem)'}, {opacity: 1, transform: 'none'}],
      {duration: 300, easing: 'ease-out'});
  }
}

const viewport = new IntersectionObserver(entries => {
  for (const entry of entries) {
    if (entry.target === thread) inView = entry.intersectionRatio >= .35;
  }
  refreshPlayback();
}, {threshold: .35});

function selectTask(replay = false) {
  scenario = document.getElementById('demo-' + task.value);
  for (const item of demo.querySelectorAll('.scenario')) item.hidden = item !== scenario;
  for (const button of taskList.children) button.setAttribute('aria-pressed', button.value === task.value);
  for (const detail of scenario.querySelectorAll('details[open]')) detail.open = false;
  thread = scenario.querySelector('.thread');
  thread.append(typing);
  inView = false;
  viewport.disconnect();
  viewport.observe(thread);
  buildSequence('yes');
  paused = preference.matches && !replay;
  position = paused ? turns.length - 1 : 0;
  showTurn();
  thread.scrollTop = 0;
}

taskList.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button || button.value === task.value) return;
  task.value = button.value;
  selectTask();
});
task.addEventListener('change', () => selectTask());
playback.addEventListener('click', () => {
  if (position === turns.length - 1) return selectTask(true);
  paused = !paused;
  refreshPlayback();
});
sequence.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  paused = true;
  position = Number(button.value);
  showTurn();
});
choices.addEventListener('click', event => {
  const button = event.target.closest('button');
  if (!button) return;
  buildSequence(button.value);
  position++;
  showTurn(true);
});
demo.addEventListener('toggle', event => {
  if (event.target.matches('details[open]')) {
    paused = true;
    refreshPlayback();
  }
}, true);
document.addEventListener('visibilitychange', refreshPlayback);
preference.addEventListener('change', () => selectTask());
demo.classList.add('interactive');
demo.querySelector('.rooms').hidden = false;
demo.querySelector('.demo-controls').hidden = false;
selectTask();
