// @vitest-environment jsdom
import React from 'react'
import { describe, it, expect, vi, afterEach } from 'vitest'
import '@testing-library/jest-dom/vitest'
import { render, screen, fireEvent, cleanup } from '@testing-library/react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import '../i18n.js'
import { buildSafeHtmlSrcDoc } from './safeHtmlDoc.js'
import MessageDetailModal from '../components/MessageDetailModal.jsx'
import { mdComponents } from '../components/FileViewerModal.jsx'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('gui-frontend-7: remote image blocking in emails, documents and captures', () => {
  it('injects CSP blocking remote images by default and permits them when requested', () => {
    const blocked = buildSafeHtmlSrcDoc('<html><head></head><body><img src="https://evil.example/px.gif"></body></html>')
    expect(blocked).toContain("img-src data:;")
    expect(blocked).not.toContain("img-src data: https:")

    const allowed = buildSafeHtmlSrcDoc('<p>Hello</p>', { allowRemoteImages: true })
    expect(allowed).toContain("img-src data: https: http:;")
  })

  it('MessageDetailModal blocks remote images in HTML emails until Load images is clicked', () => {
    const msg = {
      id: 'm1',
      subject: 'Tracked',
      sender: 'sender@example.com',
      source: 'outlook',
      body: '<html><body><p>Hi</p><img src="https://evil.example/open.gif"></body></html>',
    }
    const { container } = render(
      <MessageDetailModal message={msg} personLabel="Sender" onClose={() => {}} />
    )
    const iframe = container.querySelector('iframe[title="message-body"]')
    expect(iframe).not.toBeNull()
    expect(iframe.getAttribute('srcdoc')).toContain('img-src data:;')

    const loadBtn = screen.getByRole('button', { name: /load images/i })
    fireEvent.click(loadBtn)
    expect(iframe.getAttribute('srcdoc')).toContain('img-src data: https: http:;')
  })

  it('FileViewerModal mdComponents (shared with CaptureViewerModal) never renders <img> for remote Markdown images', () => {
    const { container } = render(
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={mdComponents}>
        {'Tracker: ![pixel](https://evil.example/p?secret=1)'}
      </ReactMarkdown>
    )
    expect(container.querySelector('img')).toBeNull()
    expect(container.textContent).toContain('pixel')
  })
})
