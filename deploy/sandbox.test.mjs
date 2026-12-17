import test from 'node:test'
import assert from 'node:assert/strict'
import { Readable } from 'node:stream'
import { execute } from './sandbox.mjs'

test('cold, warm and resumed sessions share files and signal real allocations', async () => {
  const phases = [], files = new Map()
  let box, allocations = 0
  const sdk = {
    async get({resume}) {
      assert.equal(resume, false)
      if (!box) throw { response: { status: 404 } }
      return box
    },
    async getOrCreate(options) {
      allocations++
      assert.equal(options.resume, true)
      assert.equal(options.persistent, true)
      box = {
        status: 'running', expiresAt: new Date(Date.now()+300000),
        async writeFiles([file]) { files.set(file.path, file.content) },
        async readFile({path}) { return Readable.from([files.get(path)]) },
        async runCommand({cmd,args,timeoutMs}) {
          assert.equal(cmd,'python3')
          assert.equal(timeoutMs,60000)
          assert.equal(files.get(args[0]).toString(), 'print(42)')
          files.set('result.txt',Buffer.from('42'))
          return { durationMs:10, exitCode:0, async *logs(){yield {data:'42'}} }
        }
      }
      return box
    }
  }
  const run = job => execute({name:'one', ...job}, {}, e=>phases.push(e.phase), new AbortController().signal, sdk)
  const result = await run({op:'run',code:'print(42)',language:'python',timeout:60000})
  assert.equal(result.result.output, '42')
  assert.equal((await run({op:'read',path:'result.txt'})).data, 'NDI=')
  box.status = 'stopped'
  await run({op:'read',path:'result.txt'})
  assert.equal(allocations, 2)
  assert.deepEqual(phases,['allocating','running','running','allocating','running'])
})
test('permission failures never create or execute anything', async () => {
  await assert.rejects(execute({name:'two'}, {}, assert.fail, new AbortController().signal, {
    async get(){throw new Error('forbidden')}, getOrCreate:assert.fail
  }), /forbidden/)
})
