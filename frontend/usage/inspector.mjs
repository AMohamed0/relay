import { change, latest, readSnapshot, stateFor } from './usage.mjs'
import { inCharge, verified } from './limits.mjs'

const names = new Map([['claude','Claude Code'],['codex','Codex'],['antigravity','Antigravity']])
const format = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })
function duration(ms) {
  const minutes = Math.floor(ms/60000)
  if (minutes < 1) return '<1m'
  if (minutes < 60) return minutes+'m'
  if (minutes < 1440) return Math.floor(minutes/60)+'h '+minutes%60+'m'
  return Math.floor(minutes/1440)+'d '+Math.floor(minutes%1440/60)+'h'
}

export class UsageInspector extends HTMLElement {
  #records = new Map()
  #timer
  #view = this.attachShadow({mode:'open'})

  constructor() {
    super()
    this.#view.innerHTML = `
      <style>
        :host{display:block;color:#212120;background:white;border:1px solid #deddd8;border-radius:10px;overflow:hidden}
        *{box-sizing:border-box}h3,p{margin:0}h3{font-size:17px;letter-spacing:-.4px}
        header,footer,.line{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap}
        header,footer,article{padding:18px 20px}header{background:#242425;color:white}
        button,select{cursor:pointer;background:white;color:#343431;border:1px solid #d7d5cf;
          font:600 13px/1.5 system-ui;border-radius:7px;padding:6px 10px}
        button:hover,select:hover{background:#f2f1ee}button:focus-visible,select:focus-visible{outline:3px solid #ed583b}
        footer,article+article{border-top:1px solid #e7e5e1}
        footer,small,.meta{font-size:13px;color:#65645f}.meta{margin:8px 0 0}
        .row{margin-top:14px;font-size:14px;overflow-wrap:anywhere}
        .row b{font-size:16px;font-variant-numeric:tabular-nums}
        .bar{height:6px;border-radius:5px;background:#e9e8e3;overflow:hidden;margin:6px 0}
        .bar span{display:block;height:100%;background:#526d63}
        .warning .bar span{background:#bc5c24}.warning b,.warning small{color:#9c4016}
        .muted .bar span{background:#95938e}
        #message:empty{display:none}#message{padding:10px 20px;color:#393734;background:#f2f1ee;font-size:14px}
      </style>
      <header><h3>Usage</h3><select aria-label="Show provider"><option value="">All providers</option></select></header>
      <div id="rows"></div><p id="message" role="status"></p>
      <footer><button id="open">Open readings</button><input type="file" hidden multiple accept=".json">
        <span>Least left is in charge · 10% warn · 5% prepare</span><button id="clear">Clear view</button></footer>`
    const filter = this.#view.querySelector('select')
    for (const [id, name] of names) filter.add(new Option(name, id))
    filter.onchange = () => this.#draw()
    const files = this.#view.querySelector('input')
    this.#view.querySelector('#open').onclick = () => files.click()
    files.onchange = async () => {
      try {
        const batch = new Map()
        for (const file of files.files) {
          const id = file.name.replace(/\.json$/i,'')
          if (!names.has(id) || batch.has(id) || file.size > 2*1024*1024) throw Error()
          batch.set(id, readSnapshot(JSON.parse(await file.text())))
        }
        if (batch.size) {
          this.dispatchEvent(new Event('before-import'))
          filter.value = ''
          let applied = 0
          for (const [id, data] of batch) if (this.#apply(id,data)) applied++
          this.#message(applied ? 'Updated '+applied+' provider(s) in memory.' : 'No newer readings.')
        }
      } catch {
        this.#message('Could not load readings. Select valid claude.json, codex.json or antigravity.json from Clearance.')
      } finally { files.value = '' }
    }
    this.#view.querySelector('#clear').onclick = () => this.clear()
  }

  connectedCallback() {
    this.#draw()
    this.#timer = setInterval(() => this.#draw(), 15000)
  }
  disconnectedCallback() { clearInterval(this.#timer) }
  clear() {
    this.#records.clear()
    this.#view.querySelector('select').value = ''
    this.#message('')
    this.#draw()
  }
  #message(text) { this.#view.querySelector('#message').textContent = text }

  // Feed a complete normalized snapshot from the host. Clear when identity changes.
  update(provider, snapshot) {
    if (!names.has(provider)) throw new TypeError('Unknown provider')
    return this.#apply(provider, readSnapshot(snapshot))
  }
  #apply(provider, data) {
    const previous = this.#records.get(provider)?.current
    if (latest(previous,data) !== data) return false
    this.#records.set(provider,{current:data, previous})
    this.#draw()
    return true
  }

  #draw() {
    const now = Date.now()
    const root = this.#view.querySelector('#rows')
    const filter = this.#view.querySelector('select').value
    root.replaceChildren()
    for (const [id,name] of names) {
      if (filter && filter !== id) continue
      const {current,previous} = this.#records.get(id) ?? {}
      const card = document.createElement('article')
      card.innerHTML = '<div class="line"><h3></h3><small></small></div>'
      card.querySelector('h3').textContent = name
      card.querySelector('small').textContent = current?.rows.length ?
        'Read '+duration(now-current.at)+' ago' : 'No readings'
      for (const row of current?.rows ?? []) {
        const item = document.createElement('div')
        const status = stateFor(row,now)
        const expired = status === 'Expired'
        const muted = expired || status === 'Stale'
        const warn = ['Exhausted','Prepare handoff','Low'].includes(status)
        // The limit with the least left is in charge. A used-up limit blocks and holds the others.
        const rivals = verified(current.rows, now, row.group)
        const lead = inCharge(current.rows, now, row.group)
        const role = !rivals.includes(row) ? '' : row.value === 0 ? 'Blocking' :
          lead.blocked ? 'On hold' : lead.charge === row && rivals.length > 1 ? 'In charge' : ''
        item.className = 'row '+(muted || role === 'On hold' ? 'muted' : warn ? 'warning' : '')
        item.innerHTML = '<div class="line"><span></span><b></b></div><div class="bar"><span></span></div><small></small>'
        item.querySelector('.line span').textContent = [row.group,row.label].filter(Boolean).join(' · ')
        const suffix = row.unit === '%' ? '%' : ' left'
        item.querySelector('b').textContent = expired ? 'Awaiting refresh' :
          (row.value > 0 && row.value < 0.01 ? '<0.01' : format.format(row.value))+suffix
        const bar = item.querySelector('.bar')
        bar.hidden = expired || row.unit !== '%'
        bar.firstChild.style.width = row.value+'%'
        const prior = previous?.rows.find(old => old.key === row.key)
        const delta = change(row, prior)
        const info = []
        if (role) info.push(role)
        if (muted || (warn && role !== 'Blocking')) info.push(status)
        if (row.updated !== current.at) info.push('Read '+duration(now-row.updated)+' ago')
        if (!expired) info.push(row.reset == null ? 'Reset unknown' : 'Resets in '+duration(row.reset-now))
        if (!muted && delta != null && delta !== 0)
          item.querySelector('b').title = 'Previously '+format.format(prior.value)+suffix+' in this window'
        const meta = item.querySelector('small')
        meta.textContent = info.join(' · ')
        if (row.reset != null) meta.title = new Date(row.reset).toLocaleString()
        card.append(item)
      }
      root.append(card)
    }
  }
}
customElements.define('relay-usage',UsageInspector)
