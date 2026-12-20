import event from './event.json' with { type: 'json' }

export const { venueName, venue, address, date, schedule, map } = event

const eventTime = time => new Date(`${date}T${time}:00${event.zone}`)
export const start = eventTime(schedule[0][0])
const end = eventTime(schedule.at(-1)[0])
const utc = value => value.toISOString().replace(/[-:]/g, '').slice(0, 15) + 'Z'

export const calendarFile = [
  'BEGIN:VCALENDAR',
  'VERSION:2.0',
  'PRODID:-//Nastasya and Evgeniy//Wedding//RU',
  'BEGIN:VEVENT',
  'UID:20270710-nastasya-evgeniy@wedding.local',
  'DTSTAMP:' + utc(new Date()),
  'DTSTART:' + utc(start),
  'DTEND:' + utc(end),
  'SUMMARY:Свадьба Настасьи и Евгения',
  'LOCATION:' + [venueName, venue, address].map(part => part.replaceAll(',', '\\,')).join('\\,\r\n  '),
  'DESCRIPTION:Выездная церемония в ' + schedule[1][0],
  'BEGIN:VALARM',
  'ACTION:DISPLAY',
  'TRIGGER:-P1D',
  'DESCRIPTION:Завтра свадьба Настасьи и Евгения',
  'END:VALARM',
  'END:VEVENT',
  'END:VCALENDAR',
  '',
].join('\r\n')
