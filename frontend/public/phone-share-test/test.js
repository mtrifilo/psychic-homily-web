const KEY = 'phone-share-test'
const results = JSON.parse(localStorage.getItem(KEY) || '{}')
const files = {}
const el = (tag, props = {}, ...kids) => {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...kids)
  return node
}
function record(key, value) {
  results[key] = value
  localStorage.setItem(KEY, JSON.stringify(results))
  show()
}
function show() {
  document.getElementById('out').value =
    navigator.userAgent + '\nscreen ' + screen.width + 'x' + screen.height + '\n' +
    Object.keys(results).sort().map(k => k + ': ' + results[k]).join('\n')
}
async function load(name) {
  const res = await fetch(name + '.png')
  if (!res.ok) throw new Error('picture answered ' + res.status)
  return new File([await res.blob()], 'psychic-homily-' + name + '.png', { type: 'image/png' })
}
function question(key, text) {
  const row = el('div', { className: 'row' }, el('span', { textContent: text }))
  const buttons = ['Yes', 'No'].map(answer => {
    const b = el('button', { className: 'q', type: 'button', textContent: answer })
    b.setAttribute('aria-pressed', String(results[key] === answer))
    b.onclick = () => {
      record(key, answer)
      buttons.forEach(x => x.setAttribute('aria-pressed', String(x === b)))
    }
    return b
  })
  row.append(...buttons)
  return row
}
const TESTS = [
  { id: '1 story ready', title: '1. Story picture, already loaded', name: 'story', delay: 0,
    ask: ['Is Instagram in the list?', 'Can you choose Story?', 'Can you choose Post?', 'Are all four CORNER marks visible in Story?'] },
  { id: '2 post ready', title: '2. Post picture, already loaded', name: 'post', delay: 0,
    ask: ['Can you choose Post?', 'Can you choose Story?', 'Are all four CORNER marks visible in Post?'] },
  { id: '3 wait 2s', title: '3. Story picture that takes 2 seconds', name: 'story', delay: 2000,
    ask: ['Did the share list open?'] },
  { id: '4 wait 6s', title: '4. Story picture that takes 6 seconds', name: 'story', delay: 6000,
    ask: ['Did the share list open?'] },
]
for (const t of TESTS) {
  const log = el('p', { className: 'log', textContent: results[t.id + ' result'] || '' })
  log.setAttribute('role', 'status')
  const button = el('button', { type: 'button', textContent: 'Share the picture' })
  button.onclick = async () => {
    const say = text => { log.textContent = text; record(t.id + ' result', text) }
    button.disabled = true
    try {
      let file = files[t.name]
      if (t.delay) {
        log.textContent = 'Loading...'
        await new Promise(done => setTimeout(done, t.delay))
      }
      if (!file) return say('the picture had not loaded yet, tap again')
      if (!navigator.canShare || !navigator.canShare({ files: [file] })) return say('this browser cannot share pictures')
      await navigator.share({ files: [file] })
      say('shared, or handed to an app')
    } catch (error) {
      say(error.name === 'AbortError' ? 'opened, then closed' : 'failed: ' + error.name + ' ' + error.message)
    } finally {
      button.disabled = false
    }
  }
  document.getElementById('tests').append(
    el('section', {}, el('h2', { textContent: t.title }), button, log,
      ...t.ask.map(text => question(t.id + ' | ' + text, text))))
}
document.getElementById('tests').append(
  el('section', {}, el('h2', { textContent: '5. Save with a button' }),
    el('a', { className: 'b', href: 'story.png', download: 'psychic-homily-story.png', textContent: 'Save the picture' }),
    question('5 button-save | In Photos?', 'Did it land in Photos?'),
    question('5 button-save | In Files or Downloads?', 'Or in Files or Downloads?')))
for (const box of document.querySelectorAll('[data-q]')) {
  const [key, text] = box.dataset.q.split('|')
  box.append(question(key, text))
}
document.getElementById('support').textContent =
  navigator.share ? 'This browser has a share list.' : 'This browser has no share list.'
document.getElementById('copy').onclick = async () => {
  const out = document.getElementById('out')
  try { await navigator.clipboard.writeText(out.value); document.getElementById('copied').textContent = 'Copied' }
  catch { out.select(); document.getElementById('copied').textContent = 'Select the text and copy it by hand' }
}
for (const name of ['story', 'post']) {
  load(name).then(file => { files[name] = file }, error => record('load ' + name, error.message))
}
show()
