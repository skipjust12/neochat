import http from 'node:http'
import { randomBytes } from 'node:crypto'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { resolve } from 'node:path'
import { pipeline } from 'node:stream/promises'
import { getVercelOidcToken } from '@vercel/oidc'
import { execute } from './sandbox.mjs'

let backend, credentials
const secret = randomBytes(32).toString('hex')

// Keep credentials and the upstream destination separate from sandbox jobs.
async function forwardPolza(req, res) {
  const chat = req.url === '/polza/chat'
  if (req.headers['x-neochat-bridge'] !== secret ||
      !(chat ? req.method === 'POST' : req.url === '/polza/models' && req.method === 'GET')) {
    res.writeHead(403).end()
    return
  }
  const controller = new AbortController()
  res.once('close', () => controller.abort())
  const start = Date.now()
  const headers = { accept: req.headers.accept || 'application/json' }
  if (chat) {
    headers.authorization = req.headers.authorization
    headers['content-type'] = 'application/json'
    if (req.headers['content-length']) headers['content-length'] = req.headers['content-length']
  }
  try {
    const path = chat ? 'chat/completions' : 'models?include_providers=true'
    const response = await fetch('https://polza.ai/api/v1/' + path, {
      method: req.method, headers, signal: controller.signal, redirect: 'manual',
      ...(chat ? { body: req, duplex: 'half' } : {})
    })
    console.info('Polza Node', req.method, response.status, Date.now() - start, 'ms')
    for (const name of ['content-type', 'retry-after']) {
      if (response.headers.has(name)) res.setHeader(name, response.headers.get(name))
    }
    res.writeHead(response.status)
    res.flushHeaders()
    if (response.body) await pipeline(response.body, res)
    else res.end()
  } catch (err) {
    if (controller.signal.aborted) return
    console.error('Polza Node', req.method, err.cause?.code || err.name, Date.now() - start, 'ms')
    // A provider may already have accepted the POST. Avoid a duplicate retry.
    if (!res.headersSent) res.writeHead(504).end('Polza connection failed')
    else res.destroy()
  }
}

// Private loopback only. No public route forwards to this listener.
const bridge = http.createServer(async (req, res) => {
  if (req.url.startsWith('/polza/')) return forwardPolza(req, res)
  if (req.method !== 'POST' || req.headers.authorization !== 'Bearer ' + secret) {
    res.writeHead(403).end()
    return
  }
  const controller = new AbortController()
  res.on('close', () => controller.abort())
  const emit = frame => res.write(JSON.stringify(frame) + '\n')
  try {
    let payload = ''
    req.setEncoding('utf8')
    for await (const chunk of req) {
      payload += chunk
      if (payload.length > 2 ** 20) throw new Error('oversize')
    }
    if (!credentials) throw new Error('missing OIDC')
    const result = await execute(JSON.parse(payload), credentials, emit, controller.signal)
    emit({ phase: 'done', ...result })
  } catch (e) {
    console.error('Sandbox operation failed', e.name, e.response?.status)
    emit({ error: credentials ? 'Vercel Sandbox request failed. Check project access, file paths and quota.' : 'Enable Vercel OIDC for Sandbox.' })
  } finally { res.end() }
})

async function start() {
  if (!bridge.listening) {
    bridge.listen(0, '127.0.0.1')
    await once(bridge, 'listening')
    bridge.unref()
  }
  const child = spawn(resolve('neochat'), [], {
    stdio: ['ignore', 'inherit', 'inherit', 'pipe'],
    env: { ...process.env, VERCEL: '1', ADDR: '127.0.0.1:0', REQUIRE_HTTPS: 'true',
      TRUSTED_PROXY_CIDRS: '127.0.0.1/32', NEOCHAT_BRIDGE_SECRET: secret,
      NEOCHAT_BRIDGE: 'http://127.0.0.1:' + bridge.address().port }
  })
  const shutdown = () => child.kill()
  process.once('exit', shutdown)
  child.once('exit', () => {
    process.off('exit', shutdown)
    backend = undefined
  })
  try {
    const [data] = await Promise.race([
      once(child.stdio[3], 'data'),
      once(child, 'exit').then(() => { throw new Error('initialization failed') })
    ])
    const port = Number(data.toString())
    if (!port) throw new Error('missing listener')
    return port
  } catch (err) {
    child.kill()
    throw err
  }
}

export default async function handler(req, res) {
  try {
    // Read OIDC in Vercel's request context. The internal SDK server runs
    // outside that context. Never forward the OIDC header to the model.
    if (process.env.TERMINAL_ENABLED !== 'false') {
      try {
        const token = await getVercelOidcToken()
        const claims = JSON.parse(Buffer.from(token.split('.')[1], 'base64url'))
        credentials = { token, teamId: claims.owner_id, projectId: claims.project_id }
      } catch { credentials = undefined }
    }
    backend ??= start().catch(err => { backend = undefined; throw err })
    const port = await backend
    const headers = { ...req.headers, 'x-forwarded-proto': 'https' }
    for (const key of ['x-vercel-oidc-token', 'connection', 'transfer-encoding', 'upgrade']) delete headers[key]
    const upstream = http.request({ hostname: '127.0.0.1', port, path: req.url, method: req.method, headers })
    const reply = once(upstream, 'response')
    res.once('close', () => upstream.destroy())
    req.pipe(upstream)
    const [response] = await reply
    upstream.on('error', () => response.destroy())
    const outgoing = { ...response.headers }
    for (const key of ['transfer-encoding', 'connection', 'keep-alive']) delete outgoing[key]
    res.writeHead(response.statusCode, outgoing)
    res.flushHeaders()
    await pipeline(response, res)
  } catch (err) {
    if (!res.headersSent) res.writeHead(503).end('NeoChat unavailable. Check the function logs and environment settings.')
    else res.destroy()
  }
}
