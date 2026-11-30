// Parse TeX before Markdown consumes its escapes. Code spans and fences keep their own grammar.
const markdown = window.markdownit({html: false, breaks: true});
markdown.disable('image');
markdown.inline.ruler.before('escape', 'classroom_math', (state, silent) => {
  const at = state.pos;
  const source = state.src;
  const pair = [['$$', '$$', true], ['\\[', '\\]', true], ['\\(', '\\)', false], ['$', '$', false]]
    .find(([open]) => source.startsWith(open, at));
  if (!pair) return false;
  const [open, close, display] = pair;
  const start = at + open.length;
  let end = source.indexOf(close, start);
  while (end >= 0 && source[end - 1] === '\\') end = source.indexOf(close, end + close.length);
  if (end <= start || end + close.length > state.posMax) return false;
  if (!silent) {
    const token = state.push('classroom_math', '', 0);
    token.content = source.slice(start, end);
    token.meta = {display};
  }
  state.pos = end + close.length;
  return true;
});
markdown.renderer.rules.classroom_math = (tokens, i) => {
  const token = tokens[i];
  return katex.renderToString(token.content, {displayMode: token.meta.display, throwOnError: false, trust: false});
};
function renderAnswer(element, answer) {
  element.innerHTML = markdown.render(answer);
}
