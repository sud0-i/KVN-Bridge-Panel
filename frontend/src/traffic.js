export function bytes(value, lang) {
  const units = lang === 'ru' ? ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ', 'ПБ'] : ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  const unit = Math.min(units.length - 1, Math.floor(Math.log2(Math.max(1, value)) / 10))
  const number = (value / 1024 ** unit).toLocaleString(lang, { maximumFractionDigits: 2 })
  return number + ' ' + units[unit]
}

// Fill missing intervals only within the observed part of the range.
export function timeline(report) {
  const byTime = new Map((report.series || []).map(row => [Number(row.key), row]))
  const cursor = new Date(report.from * 1000)
  const points = []
  while (cursor.getTime() / 1000 < report.until) {
    const start = cursor.getTime() / 1000
    let key = start
    if (report.step === 'month') {
      cursor.setUTCDate(1)
      key = cursor.getTime() / 1000
      cursor.setUTCMonth(cursor.getUTCMonth() + 1, 1)
    } else {
      cursor.setUTCHours(cursor.getUTCHours() + (report.step === 'day' ? 24 : 1))
    }
    const row = byTime.get(key)
    const end = Math.min(report.until, cursor.getTime() / 1000)
    const known = Boolean(row) || (start <= report.now && end > report.since)
    points.push({ start, known, down: row?.down || 0, up: row?.up || 0 })
  }
  return points
}
