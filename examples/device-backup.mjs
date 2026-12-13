// Node.js 22+. Keep the Client Key separate from the file being backed up.
import { createHash, randomUUID } from 'node:crypto'
import { readFile, rename, stat, unlink, writeFile } from 'node:fs/promises'
import { basename, dirname, join } from 'node:path'

const { UPDATE_ORIGIN, UPDATE_PROJECT, UPDATE_CLIENT_KEY, CONFIG_VERSION, SOFTWARE_VERSION, BACKUP_NOTE } = process.env
const sha256 = data => createHash('sha256').update(data).digest('hex')
const maxBytes = 16 * 1024 * 1024

async function main([command, ...args]) {
  if (!UPDATE_ORIGIN || !/^[a-z0-9][a-z0-9-]{0,35}$/.test(UPDATE_PROJECT ?? '') ||
      !/^[A-Za-z0-9_-]{43}$/.test(UPDATE_CLIENT_KEY ?? '')) {
    throw new Error('Set UPDATE_ORIGIN, UPDATE_PROJECT and UPDATE_CLIENT_KEY for this device.')
  }
  const url = new URL(UPDATE_ORIGIN)
  if (url.href !== url.origin + '/' ||
      !(url.protocol === 'https:' || (url.protocol === 'http:' && url.hostname === 'localhost'))) {
    throw new Error('Use an HTTPS origin or http://localhost for local testing.')
  }
  const base = `${url.origin}/api/v1/projects/${UPDATE_PROJECT}/backups`
  async function request(path, body, headers = {}) {
    const res = await fetch(base + path, {
      method: body ? 'POST' : 'GET', body, redirect: 'error', signal: AbortSignal.timeout(120_000),
      headers: { Authorization: `Bearer ${UPDATE_CLIENT_KEY}`, ...headers },
    })
    if (!res.ok) {
      const problem = await res.json().catch(() => ({}))
      throw new Error(`HTTP ${res.status} ${problem.error ?? res.statusText}`)
    }
    return res
  }

  if (command === 'list' && args.length === 0) {
    console.log(JSON.stringify((await (await request('')).json()).items, null, 2))
    return
  }

  if (command === 'upload' && args.length === 1) {
    const [path] = args
    const info = await stat(path)
    if (!info.isFile() || info.size < 1 || info.size > maxBytes) throw new Error('Select a non-empty file up to 16 MiB.')
    const data = await readFile(path)
    if (data.includes(UPDATE_CLIENT_KEY)) throw new Error('Remove the Client Key from the backup file.')
    const headers = {
      'Content-Type': process.env.BACKUP_CONTENT_TYPE || 'application/octet-stream',
      'X-Backup-Filename': encodeURIComponent(basename(path)),
      'X-Software-Version': encodeURIComponent(SOFTWARE_VERSION ?? ''),
      'X-Config-Version': encodeURIComponent(CONFIG_VERSION ?? ''),
      'X-Backup-Note': encodeURIComponent(BACKUP_NOTE ?? ''),
      'X-SHA256': sha256(data),
    }
    const saved = await (await request('', data, headers)).json()
    if (saved.sha256 !== headers['X-SHA256'] || saved.size !== data.length) throw new Error('Upload verification failed.')
    console.log(JSON.stringify(saved, null, 2))
    return
  }

  if (command === 'restore' && (args.length === 2 || (args.length === 3 && args[2] === '--replace'))) {
    const [id, output, replace] = args
    const { items } = await (await request('')).json()
    const item = id === 'latest' ? items[0] : items.find(entry => entry.id === id)
    if (!item || !/^[A-Za-z0-9_-]{24}$/.test(item.id)) throw new Error('Backup not found.')
    if (CONFIG_VERSION && item.configVersion !== CONFIG_VERSION) throw new Error('Incompatible config version.')
    // Pin the ID so a concurrent upload cannot change the file after selection.
    const res = await request(`/${item.id}/download`)
    if (res.headers.get('x-backup-id') !== item.id || res.headers.get('x-sha256') !== item.sha256 ||
        Number(res.headers.get('content-length')) !== item.size || item.size < 1 || item.size > maxBytes) {
      throw new Error('Unexpected backup metadata.')
    }
    const data = Buffer.from(await res.arrayBuffer())
    if (data.length !== item.size || sha256(data) !== item.sha256) throw new Error('Download verification failed.')
    // Add application-specific validation here before replacing a live config.
    if (replace) {
      const temp = join(dirname(output), `.restore-${randomUUID()}`)
      try {
        await writeFile(temp, data, { flag: 'wx', mode: 0o600, flush: true })
        await rename(temp, output)
      } finally {
        await unlink(temp).catch(() => {})
      }
    } else {
      await writeFile(output, data, { flag: 'wx', mode: 0o600, flush: true })
    }
    console.log(`Restored ${item.id} to ${output} (${data.length} bytes).`)
    return
  }

  throw new Error('Use list, upload FILE or restore ID|latest OUTPUT [--replace].')
}

main(process.argv.slice(2)).catch(error => {
  console.error(error.message)
  process.exitCode = 1
})
