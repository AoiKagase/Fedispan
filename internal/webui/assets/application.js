'use strict';
document.querySelectorAll('[data-copy]').forEach(button => {
  button.addEventListener('click', async () => {
    const value = document.getElementById(button.dataset.copy).textContent;
    const result = document.getElementById('copy-result');
    try { await navigator.clipboard.writeText(value); result.textContent = 'コピーしました。'; }
    catch { result.textContent = 'コピーできませんでした。値を選択してコピーしてください。'; }
  });
});
const metricButtons = Array.from(document.querySelectorAll('[data-metric]'));
function selectMetric(button) {
  metricButtons.forEach(item => { const selected = item === button; item.setAttribute('aria-selected', String(selected)); item.tabIndex = selected ? 0 : -1; });
  document.querySelectorAll('[data-metric-panel]').forEach(panel => { panel.hidden = panel.dataset.metricPanel !== button.dataset.metric; });
}
metricButtons.forEach((button, index) => {
  button.tabIndex = index === 0 ? 0 : -1;
  button.addEventListener('click', () => selectMetric(button));
  button.addEventListener('keydown', event => {
    let next = index;
    if (event.key === 'ArrowRight') next = (index + 1) % metricButtons.length;
    else if (event.key === 'ArrowLeft') next = (index + metricButtons.length - 1) % metricButtons.length;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = metricButtons.length - 1;
    else return;
    event.preventDefault(); selectMetric(metricButtons[next]); metricButtons[next].focus();
  });
});
