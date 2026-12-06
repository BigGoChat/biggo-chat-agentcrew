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
