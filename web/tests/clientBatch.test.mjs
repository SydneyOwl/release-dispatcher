import assert from 'node:assert/strict'
import test from 'node:test'
import { clientKeysCSV, clientNames } from '../src/projects/clientBatch.ts'

const form = { numbered: true, prefix: ' 设备 ', start: 998, count: 3, list: '' }

test('numbered client names use the requested start and keep the full number', () => {
  assert.deepEqual(clientNames(form), ['设备-998', '设备-999', '设备-1000'])
  assert.equal(clientNames({ ...form, count: 100 }).length, 100)
  for (const count of [0, 1.5, 101, 1e12]) assert.deepEqual(clientNames({ ...form, count }), [])
  assert.deepEqual(clientNames({ ...form, prefix: ' ' }), [])
  assert.deepEqual(clientNames({ ...form, start: 0 }), [])
})

test('pasted names keep their order and leave duplicates for validation', () => {
  const list = ' 北门 \r\n\r\n 南门\n   \n北门 '
  assert.deepEqual(clientNames({ ...form, numbered: false, list }), ['北门', '南门', '北门'])
})

test('CSV quotes client names, protects against formulas and preserves exact keys', () => {
  const csv = clientKeysCSV([
    { name: '前台, "左"', key: '-sample_A' },
    { name: '=1+2', key: 'sample_B' },
  ])
  assert.equal(csv, '\uFEFFname,client_key\r\n"前台, ""左""","-sample_A"\r\n"\'=1+2","sample_B"\r\n')
})
