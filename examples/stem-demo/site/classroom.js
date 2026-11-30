const form = document.querySelector('form');
const question = document.querySelector('textarea');
const output = document.querySelector('#answer');
const submit = form.querySelector('[type=submit]');
for (const example of form.querySelectorAll('[type=button]')) {
  example.onclick = () => { question.value = example.textContent; question.focus(); };
}
let pending;
form.onsubmit = async event => {
  event.preventDefault();
  if (submit.disabled) return;
  const text = question.value.trim();
  if (!text) { question.value = ''; question.reportValidity(); return; }
  if (pending?.question !== text) pending = {question: text, request_id: crypto.randomUUID()};
  submit.disabled = true;
  output.textContent = '正在送件…';
  try {
    const response = await fetch('./api/tasks', {method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(pending)});
    if (!response.ok) throw Error('送件未確認，請稍後再試。');
    const {task_id} = await response.json();
    for (let i = 0; i < 60; i++) {
      const check = await fetch('./api/tasks/' + encodeURIComponent(task_id));
      if (!check.ok) throw Error('暫時無法讀取結果，請再試一次。');
      const task = await check.json();
      if (task.status === 'succeeded') { renderAnswer(output, task.answer); pending = null; return; }
      if (['failed','cancelled'].includes(task.status)) { pending = null; throw Error('任務已結束，請重新送件。'); }
      output.textContent = task.status === 'queued' ? '已排隊，等待教室 Worker…' : '正在解題…';
      await new Promise(resolve => setTimeout(resolve, 1000));
    }
    throw Error('仍在等待 Worker，可再次送出相同問題查詢。');
  } catch (error) { output.textContent = error.message; }
  finally { submit.disabled = false; }
};
