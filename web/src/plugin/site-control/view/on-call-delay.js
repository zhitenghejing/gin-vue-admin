const labels = ['默认时段', '时段一', '时段二', '时段三']
export const maxCustomPeriods = labels.length - 1
export const periodLabel = (index) => labels[index]

function minuteOfDay(value) {
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(value)) return null
  return Number(value.slice(0, 2)) * 60 + Number(value.slice(3))
}

function clock(value) {
  const pad = (n) => String(n).padStart(2, '0')
  return pad(Math.floor(value / 60)) + ':' + pad(value % 60)
}

// Use inclusive minute ranges, splitting a midnight crossing only for display.
export function delaySchedule(policy) {
  const periods = policy.delayPeriods
  const occupied = []
  let error = ''
  if (periods.length > maxCustomPeriods) error = '含默认时段最多设置 4 个时段'
  for (const [i, period] of periods.entries()) {
    const start = minuteOfDay(period.start)
    const end = minuteOfDay(period.end)
    if (start === null || end === null) {
      error ||= '请选择' + periodLabel(i + 1) + '的起止时间'
      continue
    }
    if (start <= end) occupied.push([start, end, i])
    else occupied.push([start, 1439, i], [0, end, i])
  }
  const ranges = []
  let next = 0
  let previous
  for (const [start, end, index] of occupied.sort((a, b) => a[0] - b[0])) {
    if (start < next) error ||= periodLabel(previous + 1) + '与' + periodLabel(index + 1) + '重叠'
    if (start > next) ranges.push(clock(next) + ' – ' + clock(start - 1))
    next = Math.max(next, end + 1)
    previous = index
  }
  if (next < 1440) ranges.push(clock(next) + ' – 23:59')
  for (const [i, row] of [policy, ...periods].entries()) {
    const { delayMinutes: m, delaySeconds: s } = row
    if (!Number.isInteger(m) || !Number.isInteger(s) || m < 0 || s < 0 || s > 59 || m * 60 + s < 1 || m * 60 + s > 7200) {
      error ||= periodLabel(i) + '的等待时间应为 1 秒至 120 分钟'
    }
  }
  return { ranges, error }
}
