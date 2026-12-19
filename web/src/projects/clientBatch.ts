export function clientNames(form: { numbered: boolean; prefix: string; start: number; count: number; list: string }) {
  if (!form.numbered) return form.list.split(/[\r\n]+/).map(name => name.trim()).filter(Boolean)
  const prefix = form.prefix.trim()
  if (!prefix || !Number.isInteger(form.start) || form.start < 1 || form.start > 999999 ||
      !Number.isInteger(form.count) || form.count < 1 || form.count > 100) return []
  return Array.from({ length: form.count }, (_, i) => `${prefix}-${String(form.start + i).padStart(3, '0')}`)
}

export function clientKeysCSV(items: { name: string; key: string }[]) {
  const rows = items.map(({ name, key }) => {
    // Keep user-entered names from being interpreted as spreadsheet formulas.
    const text = /^[=+\-@＝＋－＠]/.test(name) ? "'" + name : name
    return `"${text.replaceAll('"', '""')}","${key}"`
  })
  return '\uFEFFname,client_key\r\n' + rows.join('\r\n') + '\r\n'
}
