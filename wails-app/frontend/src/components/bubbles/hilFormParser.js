// hilFormParser extracts an optional structured ```hil-form JSON block from a
// boss/agent's message and strips it from the displayed Markdown prose. When no
// explicit hil-form block is present, it falls back to extracting question rows
// (ending with "?") from Markdown tables or bullet lists so existing messages
// still offer an interactive answer form in Human in Loop.

const HIL_FORM_RE = /```hil-form\s*\n([\s\S]*?)```/i
const HIL_FORM_OPEN_RE = /```hil-form\s*\n([\s\S]*)$/i

// isLikelyTruncatedHilMessage detects when the CLI's 2000-byte preview cut off
// the end of a paused boss's message (where the ```hil-form block lives).
export function isLikelyTruncatedHilMessage(raw) {
  const text = String(raw || '').trim()
  if (!text) return false
  if (HIL_FORM_RE.test(text)) return false
  if (HIL_FORM_OPEN_RE.test(text)) return true
  return text.endsWith('…') && text.length >= 1800
}

// salvageTruncatedHilForm extracts any complete summary/question objects from
// a truncated ```hil-form JSON fragment so partial forms remain usable even if
// the full message could not be fetched.
function salvageTruncatedHilForm(partialJson) {
  const summaryMatch = partialJson.match(/"summary"\s*:\s*"((?:[^"\\]|\\.)*)"/)
  let summary = ''
  if (summaryMatch) {
    try { summary = JSON.parse(`"${summaryMatch[1]}"`).trim() } catch { summary = '' }
  }
  const questions = []
  const qArrIdx = partialJson.search(/"questions"\s*:\s*\[/)
  if (qArrIdx !== -1) {
    const start = partialJson.indexOf('[', qArrIdx)
    let depth = 0
    let inStr = false
    let esc = false
    let objStart = -1
    for (let i = start + 1; i < partialJson.length; i++) {
      const ch = partialJson[i]
      if (inStr) {
        if (esc) { esc = false }
        else if (ch === '\\') { esc = true }
        else if (ch === '"') { inStr = false }
        continue
      }
      if (ch === '"') { inStr = true; continue }
      if (ch === '{') {
        if (depth === 0) objStart = i
        depth++
      } else if (ch === '}') {
        depth--
        if (depth === 0 && objStart !== -1) {
          try {
            const q = normalizeQuestion(JSON.parse(partialJson.slice(objStart, i + 1)), questions.length)
            if (q) questions.push(q)
          } catch { /* skip malformed fragment */ }
          objStart = -1
        }
      } else if (ch === ']' && depth === 0) {
        break
      }
    }
  }
  return { summary, questions }
}

function normalizeQuestion(q, idx) {
  if (!q || typeof q !== 'object') return null
  const label = String(q.label || q.question || '').trim()
  if (!label) return null
  const id = String(q.id || `q_${idx + 1}`).trim()
  const hint = q.hint ? String(q.hint).trim() : ''
  const placeholder = q.placeholder ? String(q.placeholder).trim() : ''
  const options = Array.isArray(q.options)
    ? q.options.map(o => String(o || '').trim()).filter(Boolean)
    : []
  let type = String(q.type || '').toLowerCase().trim()
  if (!['choice', 'multi', 'boolean', 'text'].includes(type)) {
    type = options.length > 0 ? 'choice' : 'text'
  }
  if ((type === 'choice' || type === 'multi') && options.length === 0) {
    type = 'text'
  }
  return { id, label, hint, type, options, placeholder }
}

// Fallback extractor: picks up Markdown table rows (`| Question? | Context |`)
// and bullet items containing a question mark so older/plain-Markdown messages
// still get interactive inputs automatically.
function extractFallbackQuestions(markdown) {
  const out = []
  const seen = new Set()
  const lines = String(markdown || '').split('\n')

  for (const rawLine of lines) {
    const line = rawLine.trim()
    if (!line) continue

    // Markdown table row: | Question? | Affected / Context |
    if (line.startsWith('|') && line.endsWith('|')) {
      const cells = line.slice(1, -1).split('|').map(c => c.trim())
      if (cells.length >= 2 && !cells.every(c => /^[-:\s]+$/.test(c))) {
        const first = cells[0].replace(/\*\*/g, '').trim()
        const second = cells[1].replace(/\*\*/g, '').trim()
        if (first.includes('?') && first.length >= 8 && !/^question$/i.test(first)) {
          const key = first.toLowerCase()
          if (!seen.has(key)) {
            seen.add(key)
            const isYesNo = /^(is |are |can |may |would |do |have |should )/i.test(first)
            out.push({
              id: `q_${out.length + 1}`,
              label: first,
              hint: second && !/^applications? affected$/i.test(second) ? second : '',
              type: isYesNo ? 'boolean' : 'text',
              options: [],
              placeholder: 'Type your answer…',
            })
          }
        }
      }
      continue
    }

    // Bullet item with a direct question: "- **May we submit the new roles too?** ..."
    const bullet = line.match(/^[-*]\s+(.+)$/)
    if (bullet) {
      const clean = bullet[1].replace(/\*\*/g, '').trim()
      const qIdx = clean.indexOf('?')
      if (qIdx >= 8) {
        const qText = clean.slice(0, qIdx + 1).trim()
        const hint = clean.slice(qIdx + 1).replace(/^[:\s—–-]+/, '').trim()
        const key = qText.toLowerCase()
        if (!seen.has(key)) {
          seen.add(key)
          const isYesNo = /^(is |are |can |may |would |do |have |should )/i.test(qText)
          out.push({
            id: `q_${out.length + 1}`,
            label: qText,
            hint,
            type: isYesNo ? 'boolean' : 'text',
            options: [],
            placeholder: 'Type your answer…',
          })
        }
      }
    }
  }
  return out.slice(0, 8)
}

export function parseHilMessage(raw) {
  const text = String(raw || '').trim()
  if (!text) return { markdown: '', summary: '', questions: [], structured: false }

  const match = text.match(HIL_FORM_RE)
  if (match) {
    try {
      const parsed = JSON.parse(match[1])
      const questions = Array.isArray(parsed?.questions)
        ? parsed.questions.map(normalizeQuestion).filter(Boolean)
        : []
      const summary = parsed?.summary ? String(parsed.summary).trim() : ''
      const markdown = text.replace(match[0], '').trim()
      if (questions.length > 0 || summary) {
        return { markdown, summary, questions, structured: true }
      }
    } catch {
      // Malformed JSON block: fall through to plain markdown + fallback parser
    }
  }

  // Unclosed ```hil-form fence (e.g. message truncated before closing ```):
  // strip the raw JSON fragment from the displayed prose and salvage any
  // complete questions instead of dumping half a JSON block.
  const openMatch = text.match(HIL_FORM_OPEN_RE)
  if (openMatch) {
    const prose = text.slice(0, openMatch.index).trim()
    const salvaged = salvageTruncatedHilForm(openMatch[1])
    const questions = salvaged.questions.length > 0
      ? salvaged.questions
      : extractFallbackQuestions(prose)
    return {
      markdown: prose,
      summary: salvaged.summary,
      questions,
      structured: salvaged.questions.length > 0 || !!salvaged.summary,
    }
  }

  return {
    markdown: text,
    summary: '',
    questions: extractFallbackQuestions(text),
    structured: false,
  }
}

export function formatHilAnswers(questions, answers, extraNote = '') {
  const lines = []
  for (const q of questions || []) {
    const val = answers?.[q.id]
    if (Array.isArray(val)) {
      if (val.length > 0) lines.push(`- ${q.label}: ${val.join(', ')}`)
    } else if (typeof val === 'string' && val.trim()) {
      lines.push(`- ${q.label}: ${val.trim()}`)
    }
  }
  const note = String(extraNote || '').trim()
  if (lines.length === 0 && !note) return ''
  const parts = []
  if (lines.length > 0) {
    parts.push('Operator answers:\n' + lines.join('\n'))
  }
  if (note) {
    parts.push(note)
  }
  return parts.join('\n\n')
}
