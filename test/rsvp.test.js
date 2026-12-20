import assert from 'node:assert/strict'
import test from 'node:test'
import { calendarFile } from '../src/wedding.js'

test('Календарь указывает зал, сбор в 16:30 по Сургуту и напоминание за сутки', () => {
  assert.match(calendarFile, /DTSTART:20270710T113000Z\r\n/)
  assert.match(calendarFile, /DTEND:20270710T180000Z\r\n/)
  assert.match(calendarFile.replaceAll('\r\n ', ''), /LOCATION:Банкетный зал «Sfera».*«Валикас».*Барсово/)
  assert.match(calendarFile, /TRIGGER:-P1D\r\n/)
})
