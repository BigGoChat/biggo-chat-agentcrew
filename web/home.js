// Keep links to the former installation section working.
function openLegacyInstallLink() {
  if (location.hash === '#install') location.replace('/start/');
}
window.addEventListener('hashchange', openLegacyInstallLink);
openLegacyInstallLink();

const preference = matchMedia('(prefers-reduced-motion: reduce)');
const sender = turn => turn.querySelector('.sender strong').textContent;
const recipients = turn => [...turn.querySelectorAll('.sender span')].map(span => span.textContent);
function avatar(index, cli) {
  const icon = document.createElement('span');
  icon.className = cli ? 'avatar cli-logo' : 'avatar person-' + index;
  if (cli) icon.dataset.cli = cli;
  icon.setAttribute('aria-hidden', 'true');
  return icon;
}

function mountScenario(scenario) {
  scenario.append(document.querySelector('#player').content.cloneNode(true));
  const thread = scenario.querySelector('.thread');
  const playback = scenario.querySelector('.playback');
  const sequence = scenario.querySelector('.sequence');
  const status = scenario.querySelector('.turn-status');
  let turns, timer;
  let position = 0;
  let paused = preference.matches;
  let inView = false;

  const messages = [...scenario.querySelectorAll('li')];
  const people = [...new Set(messages.flatMap(turn => [sender(turn), ...recipients(turn)]))];
  const products = new Map([...scenario.querySelectorAll('.sender [data-cli]')].map(
    label => [label.textContent, label.dataset.cli]));
  const actorAvatar = name => avatar(people.indexOf(name), products.get(name));
  scenario.querySelector('.members').append(...people.map(actorAvatar));
  for (const turn of messages) {
    turn.prepend(actorAvatar(sender(turn)));
    const agents = recipients(turn).filter(name => name !== '你');
    if (agents.length) {
      const seen = document.createElement('small');
      seen.className = 'reaction';
      seen.textContent = '👀 ' + agents.join('、') + '已收到';
      const bubble = turn.querySelector('.bubble');
      bubble.insertBefore(seen, bubble.querySelector('.verified'));
    }
  }

  // A question the owner answers with buttons or boxes under it, as the
  // chat draws them: they stay there afterwards, with the answer marked.
  const ask = scenario.querySelector('.ask');
  const askTurn = ask?.closest('li');
  const options = ask ? [...ask.querySelectorAll('.ask-options button')] : [];
  const boxes = ask ? [...ask.querySelectorAll('input')] : [];
  const submit = ask?.querySelector('.ask-submit');
  let branch = options[0]?.value;

  // What is ticked becomes the answer, one option to a line, and the reply
  // names it. With nothing ticked the demo's own answer is used.
  function fillPicked() {
    if (!boxes.length) return;
    if (!boxes.some(box => box.checked)) for (const box of boxes) box.checked = 'default' in box.dataset;
    const picked = boxes.filter(box => box.checked).map(box => box.value);
    for (const slot of scenario.querySelectorAll('[data-picked]')) {
      slot.replaceChildren(...picked.flatMap((label, index) => index ? [document.createElement('br'), label] : [label]));
    }
    for (const slot of scenario.querySelectorAll('[data-picked-list]')) slot.textContent = picked.join('、');
  }

  function answer(value = branch) {
    branch = value;
    fillPicked();
    buildSequence(branch);
    position = turns.indexOf(askTurn) + 1;
    showTurn(true);
  }

  const typing = document.createElement('li');
  const typingText = document.createElement('span');
  typing.className = 'typing';
  typing.setAttribute('aria-hidden', 'true');
  typing.append(document.createElement('i'), typingText);

  thread.append(typing);

  function buildSequence(branch) {
    turns = messages.filter(turn =>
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
    // At a question the demo waits a little longer for the visitor to
    // answer, then answers by itself.
    const asking = turns[position] === askTurn;
    typingText.textContent = asking ? '換你回答，按按看' : sender(next) + '正在輸入…';
    const message = turns[position].querySelector('.bubble > p').textContent;
    const readingTime = asking ? 4500 : Math.min(2200, Math.max(1300, 800 + message.length * 25));
    timer = setTimeout(() => {
      if (asking) return answer();
      position++;
      showTurn(true);
    }, readingTime);
  }

  function showTurn(animate = false) {
    const current = turns[position];
    const delivered = turns.slice(0, position + 1);
    for (const turn of messages) {
      turn.hidden = !delivered.includes(turn);
      if (turn.hidden) turn.querySelector('details')?.removeAttribute('open');
    }
    for (const button of sequence.children) {
      button.setAttribute('aria-current', Number(button.value) === position ? 'step' : 'false');
    }
    status.textContent = (position + 1) + ' / ' + turns.length;
    if (ask) {
      const answered = position > turns.indexOf(askTurn);
      if (answered) fillPicked();
      const focused = ask.contains(document.activeElement);
      for (const option of options) {
        const selected = answered && option.value === branch;
        option.disabled = answered;
        option.classList.toggle('selected', selected);
        if (answered) option.setAttribute('aria-pressed', selected);
        else option.removeAttribute('aria-pressed');
      }
      for (const box of boxes) box.disabled = answered;
      if (submit) {
        submit.hidden = answered;
        submit.disabled = !boxes.some(box => box.checked);
      }
      ask.querySelector('.ask-note').hidden = !answered;
      if (focused && answered) playback.focus({preventScroll: true});
    }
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

  function restart(replay = false) {
    for (const detail of scenario.querySelectorAll('details[open]')) detail.open = false;
    // The first option is the one that plays by itself.
    branch = options[0]?.value;
    for (const box of boxes) box.checked = false;
    paused = preference.matches && !replay;
    if (paused) fillPicked();
    buildSequence(branch);
    position = paused ? turns.length - 1 : 0;
    showTurn();
    thread.scrollTop = 0;
  }

  playback.addEventListener('click', () => {
    if (position === turns.length - 1) return restart(true);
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
  ask?.addEventListener('click', event => {
    const button = event.target.closest('button');
    if (!button) return;
    // The visitor answered: let the reply come.
    paused = false;
    answer(button.value);
  });
  ask?.addEventListener('change', () => {
    // Ticking a box is the visitor taking over: the demo stops answering.
    paused = true;
    submit.disabled = !boxes.some(box => box.checked);
    refreshPlayback();
  });
  scenario.addEventListener('toggle', event => {
    if (event.target.matches('details[open]')) {
      paused = true;
      refreshPlayback();
    }
  }, true);
  document.addEventListener('visibilitychange', refreshPlayback);
  preference.addEventListener('change', () => restart());
  scenario.classList.add('interactive');
  restart();
  new IntersectionObserver(([entry]) => {
    inView = entry.intersectionRatio >= .45;
    refreshPlayback();
  }, {threshold: .45}).observe(thread);
}

document.querySelectorAll('.scenario').forEach(mountScenario);

async function mountHandoff(figure) {
  const canvas = figure.querySelector('canvas');
  const toggle = figure.querySelector('.motion-toggle');
  let paused = preference.matches;
  const { mountField } = await import('./field.js');
  const field = mountField(canvas, false, () => !paused);

  function setPaused(value) {
    paused = value;
    const label = paused ? '播放交接動畫' : '暫停交接動畫';
    toggle.setAttribute('aria-label', label);
    toggle.title = label;
    toggle.classList.toggle('paused', paused);
    field.reset();
  }
  toggle.addEventListener('click', () => setPaused(!paused));
  preference.addEventListener('change', event => setPaused(event.matches));
  setPaused(paused);
}

// The artwork has a poster so the chat demo can run independently of WebGL.
mountHandoff(document.querySelector('.handoff')).catch(() => {});
