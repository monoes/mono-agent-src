// safeHtmlDoc injects a Content-Security-Policy meta tag into untrusted HTML
// documents rendered in sandboxed iframes (synced emails, HTML vault files).
// By default remote images are blocked (only data: images are allowed) so
// tracking pixels and exfiltration URLs are never fetched automatically; once
// the user explicitly clicks "Load images", https:/http: images are permitted.

const CSP_BLOCK_REMOTE =
  "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:;"
const CSP_ALLOW_REMOTE =
  "default-src 'none'; style-src 'unsafe-inline'; img-src data: https: http:; font-src data:;"

export function buildSafeHtmlSrcDoc(rawHtml, { allowRemoteImages = false } = {}) {
  const html = String(rawHtml || '')
  const policy = allowRemoteImages ? CSP_ALLOW_REMOTE : CSP_BLOCK_REMOTE
  const meta = `<meta http-equiv="Content-Security-Policy" content="${policy}">`
  if (/<head[\s>]/i.test(html)) {
    return html.replace(/<head([^>]*)>/i, `<head$1>${meta}`)
  }
  if (/<html[\s>]/i.test(html)) {
    return html.replace(/<html([^>]*)>/i, `<html$1><head>${meta}</head>`)
  }
  return `<!doctype html><html><head>${meta}</head><body>${html}</body></html>`
}
