import { mountField } from './field.js';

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

const steps = document.querySelector('.steps');
const turns = document.querySelectorAll('[data-step]');
function selectStep() {
  const index = Number(steps.querySelector(':checked').value);
  turns.forEach((turn, i) => { turn.hidden = i !== index; });
  document.querySelector('#left-role').textContent = index === 0 ? '你' : '活動助理';
  document.querySelector('#right-role').textContent = index === 0 ? '活動助理' : '網頁助理';
  document.querySelector('#direction').textContent = index === 2 ? '←' : '→';
  document.querySelector('.room-field').dataset.stage = index;
  room.setStage(index);
}
steps.addEventListener('change', selectStep);
selectStep();
steps.hidden = false;
