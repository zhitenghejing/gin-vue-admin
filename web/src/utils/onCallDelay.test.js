import test from 'node:test'
import assert from 'node:assert/strict'
import { delaySchedule } from '../plugin/site-control/view/on-call-delay.js'

const period = (start, end) => ({ start, end, delayMinutes: 5, delaySeconds: 0 })
const plan = (...delayPeriods) => delaySchedule({ delayMinutes: 0, delaySeconds: 1, delayPeriods })

test('恢复等待默认覆盖全天，新增时段按整分钟扣除，删除后归还', () => {
  const periods = [period('19:01', '19:01'), period('06:00', '08:59'), period('15:30', '16:00')]
  assert.deepEqual(plan(), { ranges: ['00:00 – 23:59'], error: '' })
  assert.deepEqual(plan(...periods).ranges, ['00:00 – 05:59', '09:00 – 15:29', '16:01 – 19:00', '19:02 – 23:59'])
  periods.splice(1, 1)
  assert.deepEqual(plan(...periods).ranges, ['00:00 – 15:29', '16:01 – 19:00', '19:02 – 23:59'])
})

test('恢复等待允许跨午夜以及相邻时段，拒绝交叠、空时间和第四个自定义时段', () => {
  const night = period('22:00', '07:59')
  assert.deepEqual(plan(night, period('08:00', '08:59')), { ranges: ['09:00 – 21:59'], error: '' })
  assert.match(plan(night, period('07:59', '09:00')).error, /时段一与时段二重叠/)
  assert.match(plan(night, period('21:00', '22:00')).error, /重叠/)
  assert.match(plan(period('', '12:00')).error, /时段一的起止时间/)
  assert.match(plan(night, night, night, night).error, /最多/)
})

test('默认及新增时段等待支持秒级，禁止零时长及越界值', () => {
  for (const [delayMinutes, delaySeconds] of [[0, 0], [0, 60], [1, -1], [120, 1], [null, 1]]) {
    const duration = { delayMinutes, delaySeconds }
    assert.ok(delaySchedule({ ...duration, delayPeriods: [] }).error)
    assert.ok(plan({ ...period('11:00', '12:00'), ...duration }).error)
  }
})
