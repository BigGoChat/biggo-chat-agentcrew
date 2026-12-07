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
  const choices = scenario.querySelector('.approval-choices');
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

  // A question with several answers: what is ticked becomes the answer,
  // and the reply names it.
  const boxes = choices ? [...choices.querySelectorAll('input')] : [];
  function fillPicked() {
    const picked = boxes.filter(box => box.checked).map(box => box.value);
    for (const slot of scenario.querySelectorAll('[data-picked]')) {
      slot.replaceChildren(...picked.flatMap((label, index) => {
        const chip = document.createElement('span');
        chip.className = 'pressed';
        chip.textContent = label;
        return index ? [' ', chip] : [chip];
      }));
    }
    for (const slot of scenario.querySelectorAll('[data-picked-list]')) slot.textContent = picked.join('、');
    choices.querySelector('button').disabled = !picked.length;
  }
  if (boxes.length) {
    choices.addEventListener('change', fillPicked);
    fillPicked();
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
    typingText.textContent = sender(next) + '正在輸入…';
    const message = turns[position].querySelector('.bubble > p').textContent;
    const readingTime = Math.min(2200, Math.max(1300, 800 + message.length * 25));
    timer = setTimeout(() => {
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
    if (choices) {
      const choiceFocused = choices.contains(document.activeElement);
      choices.hidden = position !== 1;
      if (choiceFocused && choices.hidden) playback.focus({preventScroll: true});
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
    // The first choice is the one that plays by itself.
    buildSequence(choices?.querySelector('button').value);
    paused = preference.matches && !replay;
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
  choices?.addEventListener('click', event => {
    const button = event.target.closest('button');
    if (!button) return;
    buildSequence(button.value);
    position++;
    showTurn(true);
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
