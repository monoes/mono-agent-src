// @vitest-environment jsdom
// A host card's own words are shown in the reader's language; an agent's card,
// and a host card's bound data, are shown as written (#1792). Every word the Go
// card builders put on their golden cards is either translated here or is the
// test record's own data.
import { describe, expect, it, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import i18n from '../../i18n.js'
import en from '../../locales/en.json'
import es from '../../locales/es.json'
import { A2UISurface } from './A2UISurface.jsx'
import { applySurfaceEvent } from '../../lib/a2uiModel.js'
import { HOST_PATTERNS, HOST_PREFIXES, HOST_TEXTS, hostText } from './hostText.js'

afterEach(async () => { cleanup(); await i18n.changeLanguage('en') })

const golden = join(__dirname, '..', '..', '..', '..', '..', 'internal', 'a2ui', 'surfaces', 'testdata')
// The records of the golden cards: names, fields and values the host shows as they are.
const RECORD_DATA = new Set(['Send welcome DM', 'followers', '1200', 'note', 'vip', 'recipient', '@sara', 'delay_minutes', 'message',
  'Ship the docs', 'Rewrite the install guide', 'dm', 'cc: bob@example.com'])

const known = s => Object.hasOwn(HOST_TEXTS, s) || Object.keys(HOST_PREFIXES).some(p => s.startsWith(p)) || HOST_PATTERNS.some(p => p.re.test(s))

describe('host card words', () => {
  it('have a key in English and Spanish, the English one as the host writes it', () => {
    for (const [text, key] of Object.entries(HOST_TEXTS)) {
      expect(en.a2uiHost[key], key).toBe(text)
      expect(es.a2uiHost[key], key).toBeTruthy()
    }
    for (const [start, key] of Object.entries(HOST_PREFIXES)) {
      expect(en.a2uiHost[key], key).toBe(start.trim())
      expect(es.a2uiHost[key], key).toBeTruthy()
    }
    for (const p of HOST_PATTERNS) {
      expect(en.a2uiHost[p.key], p.key).toBeTruthy()
      expect(es.a2uiHost[p.key], p.key).toBeTruthy()
    }
  })

  it('cover every literal word of the golden host cards', () => {
    const files = readdirSync(golden).filter(f => f.endsWith('.golden.json'))
    expect(files.length).toBeGreaterThan(2)
    const missing = []
    for (const f of files) {
      const doc = JSON.parse(readFileSync(join(golden, f), 'utf8'))
      for (const m of Array.isArray(doc) ? doc : [doc]) {
        for (const c of (m.createSurface || m.updateComponents || {}).components || []) {
          for (const s of [c.text, c.label]) {
            if (typeof s === 'string' && !known(s) && !RECORD_DATA.has(s)) missing.push(`${f}: ${s}`)
          }
        }
      }
    }
    expect(missing).toEqual([])
  })

  it('translate whole texts, starts and numbers on a host card only', async () => {
    await i18n.changeLanguage('es')
    const t = i18n.t.bind(i18n)
    expect(hostText('Approve', true, true, t)).toBe('Aprobar')
    expect(hostText('To: Ada', true, true, t)).toBe('Para: Ada')
    expect(hostText('Plan, round 2', true, true, t)).toBe('Plan, ronda 2')
    expect(hostText('Approve', false, true, t)).toBe('Approve')
    // A question card's own text is a worker's words: no start is translated there.
    expect(hostText('To: Ada', true, false, t)).toBe('To: Ada')
    expect(hostText('Something new', true, true, t)).toBe('Something new')
  })
})

const card = (provenance, id) => {
  const message = { version: '1.0', createSurface: { surfaceId: id, dataModel: { summary: 'Approve' }, components: [
    { id: 'root', component: 'Column', children: ['who', 'sum', 'go'] },
    { id: 'who', component: 'Text', text: 'To: Ada' },
    { id: 'sum', component: 'Text', text: { '@path': '/summary' } },
    { id: 'gl', component: 'Text', text: 'Approve' },
    { id: 'go', component: 'Button', child: 'gl', action: { event: { name: 'hil.approve', context: {} } } },
  ] } }
  return applySurfaceEvent([], { surfaceId: id, provenance, message }, 1)[0]
}

describe('a card in Spanish', () => {
  it('shows a host card in Spanish and its bound data as written', async () => {
    await i18n.changeLanguage('es')
    render(<A2UISurface surface={card('system', 'hil-1')} />)
    expect(screen.getByRole('button', { name: 'Aprobar' })).toBeTruthy()
    expect(screen.getByText('Para: Ada')).toBeTruthy()
    expect(screen.getByText('Approve')).toBeTruthy() // the bound summary
  })

  it("shows an agent's card as the agent wrote it", async () => {
    await i18n.changeLanguage('es')
    render(<A2UISurface surface={card('agent', 'agent-1')} />)
    expect(screen.getByRole('button', { name: 'Approve' })).toBeTruthy()
    expect(screen.getByText('To: Ada')).toBeTruthy()
  })
})
