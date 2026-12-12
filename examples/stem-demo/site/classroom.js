const form = document.querySelector('form');
const question = document.querySelector('textarea');
const output = document.querySelector('#answer');
const submit = form.querySelector('[type=submit]');
for (const example of form.querySelectorAll('[type=button]')) {
  example.onclick = () => { question.value = example.textContent; question.focus(); };
}
const stop = document.querySelector('#stop');
let pending, lesson, needsInput = false, cancelRequested = false;
stop.onclick = () => { cancelRequested = true; stop.disabled = true; if (!submit.disabled) run(); };

async function request(path, data) {
  const response = await fetch('./api/lessons' + path, data && {
    method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(data)
  });
  if (!response.ok) throw Error('尚未確認結果，請再試一次。');
  return response.json();
}

async function run() {
  if (submit.disabled) return;
  submit.disabled = true;
  stop.hidden = true;
  output.textContent = '正在確認進度…';
  try {
    let task;
    if (!lesson || (needsInput && !cancelRequested)) {
      const text = question.value.trim();
      if (!text) { question.value = ''; question.reportValidity(); return; }
      if (pending?.question !== text) pending = {question: text, request_id: crypto.randomUUID()};
      task = await request(lesson ? '/' + lesson + '/reply' : '', pending);
      lesson = task.lesson;
      pending = null;
      needsInput = false;
    }
    for (let i = 0; i < 60 || cancelRequested; i++) {
      if (cancelRequested) {
        needsInput = false;
        pending = null;
        cancelRequested = false;
        task = await request('/' + lesson + '/cancel', {});
      }
      task ??= await request('/' + lesson);
      if (cancelRequested && !['completed', 'failed', 'rejected', 'canceled'].includes(task.status)) continue;
      if (task.status === 'input_required') {
        needsInput = true;
        question.value = '';
        question.focus();
        output.textContent = '請補充題目條件，再送出補充。';
        return;
      }
      if (task.status === 'auth_required') {
        output.textContent = '請聯絡教室管理員完成授權，請勿輸入密碼或權杖。';
        return;
      }
      if (task.status === 'completed') { lesson = null; renderAnswer(output, task.answer); return; }
      if (['failed','rejected','canceled'].includes(task.status)) {
        lesson = null;
        needsInput = false;
        pending = null;
        output.textContent = task.status === 'canceled' ? '已取消解題。' : '無法解題，請重新送件。';
        return;
      }
      stop.hidden = false;
      output.textContent = task.status === 'submitted' ? '已排隊，等待教室 Worker…' : '正在解題…';
      await new Promise(resolve => setTimeout(resolve, 1000));
      task = null;
    }
    output.textContent = '仍在等待 Worker，可繼續查詢。';
  } catch (error) { output.textContent = error.message; }
  finally {
    cancelRequested = false;
    submit.disabled = false;
    submit.textContent = needsInput ? '送出補充' : lesson ? '繼續查詢' : '送出問題';
    stop.hidden = !lesson;
    stop.disabled = false;
  }
}
form.onsubmit = event => { event.preventDefault(); run(); };
