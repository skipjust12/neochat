import { Sandbox } from '@vercel/sandbox'
import { randomUUID } from 'node:crypto'

const pending = new Map()
const sessionMs = 300_000
const maxBytes = 25 * 1024 ** 2

// Probe without resuming. Share creation across simultaneous calls in one turn.
async function acquire(job, auth, emit, sdk) {
  const name = job.name
  if (pending.has(name)) {
    emit({ phase: 'allocating' })
    return pending.get(name)
  }
  let box
  try {
    box = await sdk.get({ ...auth, name, resume: false })
  } catch (e) {
    if (e.response?.status !== 404) throw e
  }
  if (box) {
    // The SDK's status getter throws when there is no active session.
    let active = false
    try { active = box.status === 'running' } catch {}
    if (active) {
      const remaining = box.expiresAt?.getTime() - Date.now()
      if (remaining < (job.timeout || 30000) + 15000) await box.extendTimeout(sessionMs - remaining)
      return box
    }
  }
  emit({ phase: 'allocating' })
  if (pending.has(name)) return pending.get(name)
  const promise = sdk.getOrCreate({
    ...auth, name, resume: true, runtime: 'python3.13', timeout: sessionMs,
    persistent: !job.temporary,
    ...(!job.temporary && { keepLastSnapshots: { count: 1 } })
  })
  pending.set(name, promise)
  try { return await promise } finally { pending.delete(name) }
}

export async function execute(job, auth, emit, signal, sdk = Sandbox) {
  const box = await acquire(job, auth, emit, sdk)
  signal.throwIfAborted()
  emit({ phase: 'running' })
  if (job.op === 'read') {
    const file = await box.readFile({ path: job.path }, { signal })
    if (!file) return { error: 'File not found in this sandbox.' }
    const chunks = []
    let size = 0
    for await (const chunk of file) {
      size += chunk.length
      if (size > maxBytes) return { error: 'File exceeds 25 MiB. Compress or split it.' }
      chunks.push(chunk)
    }
    return { data: Buffer.concat(chunks).toString('base64') }
  }
  if (job.op !== 'run') throw new Error('Unsupported operation')
  let cmd = 'bash', args = ['-c', job.command]
  if (job.code) {
    const python = job.language === 'python'
    const path = '.neo-' + randomUUID() + (python ? '.py' : '.sh')
    await box.writeFiles([{ path, content: Buffer.from(job.code) }], { signal })
    cmd = python ? 'python3' : 'bash'
    args = [path]
  }
  let command
  const stop = () => command?.kill('SIGKILL').catch(() => {})
  signal.addEventListener('abort', stop, { once: true })
  try {
    const result = await box.runCommand({
      cmd, args, timeoutMs: job.timeout, signal,
      onStart(c) { command = c; if (signal.aborted) stop() }
    })
    let output = '', truncated = false
    for await (const entry of result.logs({ signal })) {
      output += entry.data
      if (output.length > 100000) {
        output = output.slice(0, 50000) + output.slice(-50000)
        truncated = true
      }
    }
    const ms = result.durationMs || 0
    return { result: { output, truncated, exitCode: result.exitCode, duration: ms * 1e6,
      timedOut: result.exitCode !== 0 && ms >= job.timeout } }
  } finally { signal.removeEventListener('abort', stop) }
}
