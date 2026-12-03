import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../../services/api.js'
import { visible } from '../ApprovalCommand.jsx'

const mono = 'var(--font-mono)'
const SEEN = 'monoagent:folderSetupSeen:v1'

const seen = () => {
  try { return JSON.parse(localStorage.getItem(SEEN)) || {} } catch { return {} }
}
const markSeen = (folder, at) => {
  try { localStorage.setItem(SEEN, JSON.stringify({ ...seen(), [folder]: at })) } catch { /* shown again next time */ }
}

// topFolders groups the new paths by the folder that was already there.
const topFolders = paths => paths.reduce((groups, p) => {
  const top = p.split('/')[0]
  ;(groups[top] ||= []).push(p)
  return groups
}, {})

// FolderSetupNotice says what a coder setup added to a folder of the user's
// own (`coder workspace added`): the files, that they change how the coding
// agent behaves there, and where they are hidden from git. It is shown until
// dismissed, and again when more is added.
export function FolderSetupNotice({ cwd, conversationId = '' }) {
  const { t } = useTranslation()
  const [info, setInfo] = useState(null)
  useEffect(() => {
    let live = true
    setInfo(null)
    Promise.resolve().then(() => api.coderFolderAdded(cwd))
      .then(r => { if (live && r?.at && seen()[r.folder] !== r.at) setInfo(r) })
      .catch(() => {}) // a notice that cannot be read is not worth an error in the chat
    return () => { live = false }
  }, [cwd, conversationId])
  if (!info) return null

  const added = info.added || []
  const inside = info.inside || []
  const files = added.length + inside.length > 0
  const dismiss = () => { markSeen(info.folder, info.at); setInfo(null) }
  const lines = [
    files && (info.target === 'claude' ? t('coderFolder.addedEffectClaude') : t('coderFolder.addedEffectOther')),
    files && !info.git && t('coderFolder.addedNoGit'),
    files && info.git && !info.hidden && t('coderFolder.addedNotHidden'),
    info.hidden && t('coderFolder.addedHidden', { path: info.exclude }),
    info.hidden && info.shared && t('coderFolder.addedShared'),
    info.gitignore === 'moved' && info.hidden && t('coderFolder.ignoreMoved'),
    info.gitignore === 'left' && t('coderFolder.ignoreLeft'),
    info.gitignore === 'changed' && t('coderFolder.ignoreChanged'),
  ].filter(Boolean)

  return (
    <div role="status" data-testid="folder-setup-notice" style={{
      flexShrink: 0, maxHeight: '35%', overflowY: 'auto', padding: '8px 12px', fontFamily: mono, fontSize: 11,
      borderBottom: '1px solid rgba(245,158,11,0.35)', background: 'rgba(245,158,11,0.08)', overflowWrap: 'anywhere',
    }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
        <strong style={{ flex: 1 }}>{t('coderFolder.addedTitle')}</strong>
        <button type="button" className="btn btn-ghost btn-sm" onClick={dismiss} style={{ fontSize: 10 }}>{t('coderFolder.addedDismiss')}</button>
      </div>
      {files && (
        <>
          <div style={{ marginTop: 4 }}>{visible(t('coderFolder.addedIntro', { folder: info.folder }))}</div>
          <ul style={{ margin: '4px 0', paddingLeft: 18 }}>
            {added.map(p => <li key={p}>{visible(p)}</li>)}
            {Object.entries(topFolders(inside)).map(([folder, paths]) => (
              <li key={`in:${folder}`}>
                <details>
                  <summary>{visible(t('coderFolder.addedInside', { count: paths.length, folder: `${folder}/` }))}</summary>
                  <ul style={{ margin: '2px 0', paddingLeft: 16 }}>{paths.map(p => <li key={p}>{visible(p)}</li>)}</ul>
                </details>
              </li>
            ))}
          </ul>
        </>
      )}
      {lines.map(line => <div key={line} style={{ marginTop: 4 }}>{visible(line)}</div>)}
    </div>
  )
}
