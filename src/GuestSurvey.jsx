import { useEffect, useId, useRef, useState } from 'react'
import { attendanceOptions, yesNoOptions, drinkOptions, noAlcohol } from './choices'
import { calendarFile, start } from './wedding'

const decisionDate = new Date(start)
decisionDate.setUTCMonth(decisionDate.getUTCMonth() - 1)
const calendarUrl = 'data:text/calendar;charset=utf-8,' + encodeURIComponent(calendarFile)

function Choices({ name, label, options, multiple = false, onChange }) {
  return (
    <fieldset onChange={onChange}>
      <legend className="mb-1 font-semibold">{label}</legend>
      {options.map(option => (
        <label key={option} className="flex min-h-[30px] cursor-pointer items-center gap-2.5 text-[15px]">
          <input type={multiple ? 'checkbox' : 'radio'} className="size-[18px] accent-wine"
            name={name} value={option} required={!multiple} />
          {option}
        </label>
      ))}
    </fieldset>
  )
}

function selectDrink({ target, currentTarget }) {
  if (!target.checked) return
  for (const input of currentTarget.elements) {
    if (input !== target && (target.value === noAlcohol || input.value === noAlcohol)) {
      input.checked = false
    }
  }
}

function Allergies() {
  const [hasAllergies, setHasAllergies] = useState(false)

  return (
    <>
      <Choices name="hasAllergies" label="Есть ли у вас пищевая аллергия или непереносимость продуктов?"
        options={yesNoOptions} onChange={event => setHasAllergies(event.target.value === 'Да')} />
      {hasAllergies && (
        <label className="block font-semibold">
          Какие продукты нужно исключить?
          <input required name="allergies" maxLength={1000} pattern=".*\S.*" placeholder="Например, орехи или молоко"
            className="mt-2 block h-11 w-full rounded-lg border border-gray-300 px-3 font-normal" />
        </label>
      )}
    </>
  )
}

function EditLink({ token }) {
  const [copy, setCopy] = useState('idle')
  const link = `${location.origin}/#edit=${token}`

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(link)
      setCopy('copied')
    } catch {
      setCopy('manual')
    }
  }

  return (
    <div className="space-y-2 border-t border-wine/20 pt-4 text-[15px]">
      <p>Сохраните личную ссылку, чтобы изменить решение до начала свадьбы. Никому её не пересылайте. После привязки к Telegram изменить ответ можно будет только в боте в разделе «Моя анкета».</p>
      <button type="button" className="py-2 font-semibold text-wine underline underline-offset-4" onClick={copyLink}>
        {copy === 'copied' ? 'Личная ссылка скопирована' : 'Сохранить ссылку для изменения ответа'}
      </button>
      {copy === 'manual' && (
        <label className="block">Скопируйте ссылку вручную
          <input className="mt-1 w-full rounded border p-2" readOnly value={link} onFocus={e => e.target.select()} />
        </label>
      )}
    </div>
  )
}

function DeclineVisit() {
  const dialog = useRef(null)
  const [status, setStatus] = useState('ready')
  const [token, setToken] = useState('')

  useEffect(() => {
    function openLink() {
      const value = new URLSearchParams(location.hash.slice(1)).get('decline')
      if (!value) return
      history.replaceState(null, '', location.pathname + location.search)
      setToken(value)
      setStatus('ready')
      dialog.current.showModal()
    }
    openLink()
    window.addEventListener('hashchange', openLink)
    return () => window.removeEventListener('hashchange', openLink)
  }, [])

  async function decline() {
    setStatus('saving')
    try {
      const response = await fetch('/api/rsvp', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ declineToken: token }),
      })
      if (response.status === 410) return setStatus('invalid')
      if (!response.ok || !(await response.json()).declined) throw new Error()
      setStatus('saved')
    } catch {
      setStatus('error')
    }
  }

  const finished = status === 'saved' || status === 'invalid'
  return (
    <dialog ref={dialog} aria-labelledby="decline-title" onCancel={e => { if (status === 'saving') e.preventDefault() }}
      className="fixed inset-0 m-auto w-[min(90%,420px)] space-y-5 rounded-3xl bg-white p-6 text-center text-copy backdrop:bg-black/35">
      <h2 id="decline-title">{status === 'saved' ? 'Спасибо, что сообщили!' : 'Отказ от визита'}</h2>
      <p role="status">
        {status === 'saved' ? 'Мы сохранили ваш отказ и предупредим организаторов.'
          : status === 'invalid' ? 'Ссылка уже использована или недействительна. Если вы привязали анкету к Telegram, откройте «Моя анкета» в боте.'
          : status === 'error' ? 'Не удалось получить подтверждение. Попробуйте ещё раз.'
          : 'Вы точно не сможете прийти? Мы предупредим организаторов и оставим в анкете только имя и отказ.'}
      </p>
      {!finished && (
        <button type="button" className="action w-full" disabled={status === 'saving'} onClick={decline}>
          {status === 'saving' ? 'Сохраняем…' : 'Да, не смогу прийти'}
        </button>
      )}
      <button type="button" className="py-2 underline underline-offset-4" disabled={status === 'saving'} onClick={() => dialog.current.close()}>
        {finished ? 'Закрыть' : 'Оставить всё как есть'}
      </button>
    </dialog>
  )
}

function EditVisit({ bot }) {
  const [token, setToken] = useState('')
  useEffect(() => {
    function openLink() {
      const value = new URLSearchParams(location.hash.slice(1)).get('edit')
      if (!value) return
      history.replaceState(null, '', location.pathname + location.search)
      setToken(value)
    }
    openLink()
    window.addEventListener('hashchange', openLink)
    return () => window.removeEventListener('hashchange', openLink)
  }, [])

  return token && <GuestForm key={token} editToken={token} bot={bot} onClose={() => setToken('')} />
}

function replyMessage(attending, unsure) {
  if (attending) return 'Спасибо! Будем рады видеть вас на свадьбе.'
  if (!unsure) return 'Спасибо, что сообщили! Нам будет вас не хватать. Если планы изменятся, мы будем очень рады вас видеть! 🤍'
  return Date.now() < decisionDate.getTime()
    ? 'Спасибо за ответ! Мы понимаем, что планы могут измениться. Будем благодарны, если вы сообщите нам о своём решении до 10 июня 2027 года.'
    : 'Спасибо за ответ! Пожалуйста, сообщите нам, когда определитесь.'
}

function GuestForm({ guest, bot, editToken, onClose }) {
  const dialog = useRef(null)
  const titleId = useId()
  const [attendance, setAttendance] = useState('')
  const attending = attendance === attendanceOptions[0]
  const unsure = attendance === attendanceOptions[2]
  useEffect(() => {
    if (editToken) dialog.current.showModal()
  }, [editToken])
  const [telegramStart, setTelegramStart] = useState('')
  const [personalLink, setPersonalLink] = useState('')
  const [status, setStatus] = useState('idle')

  async function submit(event) {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    const name = fields.get('name')?.trim()
    if ((!editToken && !name) || status === 'saving') return
    setStatus('saving')
    try {
      const response = await fetch('/api/rsvp', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          editToken,
          name,
          attendance: fields.get('attendance'),
          transfer: fields.get('transfer'),
          drinks: fields.getAll('drinks'),
          allergies: fields.get('allergies')?.trim() ?? fields.get('hasAllergies'),
          wishes: fields.get('wishes')?.trim() ?? '',
        }),
      })
      if (response.status === 410) return setStatus('invalid')
      if (response.status !== (editToken ? 200 : 201)) throw new Error()
      const { saved, telegramStart, editToken: link } = await response.json()
      if (!saved) throw new Error()
      setTelegramStart(telegramStart)
      setPersonalLink(link)
      dialog.current.scrollTop = 0
      setStatus('saved')
    } catch {
      setStatus('error')
    }
  }

  return (
    <>
      {!editToken && <button type="button" className="guest-link wrap-anywhere" onClick={() => dialog.current.showModal()}>
        <span>{guest ? `Опрос для гостя: ${guest}` : 'Заполнить анкету гостя'}</span>
      </button>}
      <dialog ref={dialog} onCancel={onClose} aria-labelledby={titleId}
        className="fixed inset-0 mx-auto mt-auto max-h-[92dvh] w-full max-w-[500px] overscroll-contain rounded-t-[28px] bg-white p-5 text-left font-[Arial,sans-serif] text-black shadow-xl backdrop:bg-black/35 sm:my-auto sm:rounded-[28px]">
        <div className="mx-auto -mt-2 mb-5 h-1 w-9 rounded-full bg-gray-200 sm:hidden" />
        <div className="mb-3 flex items-center justify-between gap-2">
          <h3 id={titleId} className="text-[22px] font-semibold wrap-anywhere">
            {editToken ? 'Изменить решение' : 'Анкета гостя'}{guest && `: ${guest}`}
          </h3>
          <button type="button" aria-label="Закрыть" onClick={onClose ?? (() => dialog.current.close())}
            className="grid size-9 shrink-0 place-items-center rounded-full text-2xl text-gray-500 shadow-lg">×</button>
        </div>
        {status === 'invalid' ? (
          <p role="alert">Ссылка недействительна или срок изменения ответа истёк. Если вы привязали анкету к Telegram, откройте «Моя анкета» в боте. В остальных случаях свяжитесь с молодожёнами.</p>
        ) : status === 'saved' ? (
          <div className="space-y-5">
            <p role="status">{replyMessage(attending, unsure)}</p>
            {personalLink && <EditLink token={personalLink} />}
            {bot && telegramStart && (
              <>
                <p>Откройте бота и нажмите «Запустить». Ссылка для привязки действует 24 часа. {attending
                  ? 'Бот напомнит о свадьбе и попросит подтвердить визит.'
                  : unsure ? 'Бот один раз напомнит об ответе в последний месяц перед свадьбой.' : 'При отказе напоминания не придут.'}</p>
                <a className="action" href={`${bot}?start=${telegramStart}`} target="_blank" rel="noreferrer">Привязать анкету к Telegram</a>
              </>
            )}
            {attending && <a className="action" download="wedding.ics" href={calendarUrl}>Добавить в календарь</a>}
            <button type="button" className="underline underline-offset-4" onClick={() => {
              if (editToken) return onClose()
              setAttendance('')
              setStatus('idle')
            }}>
              {editToken ? 'Готово' : 'Заполнить ещё одну анкету'}
            </button>
          </div>
        ) : (
          <form onSubmit={submit} className="space-y-4">
            {!editToken && <label className="block font-semibold">
              Имя и фамилия
              <input required name="name" autoComplete="name" maxLength={100} pattern=".*\S.*" defaultValue={guest}
                className="mt-2 block h-11 w-full rounded-lg border border-gray-300 px-3 font-normal" />
            </label>}
            <Choices name="attendance" label="Придёте ли вы на праздник?" options={attendanceOptions}
              onChange={event => setAttendance(event.target.value)} />
            <p className="text-sm text-wine">{editToken
              ? 'Ваше имя сохранится. Новый ответ заменит предыдущий. Если вы не придёте или пока не уверены, дополнительные ответы будут удалены.'
              : 'Если планы изменятся, вы сможете изменить решение по личной ссылке до начала свадьбы.'}</p>
            {attending && (
              <>
                <Choices name="transfer" label="Понадобится ли вам трансфер?" options={yesNoOptions} />
                <Choices name="drinks" label="Ваши предпочтения по напиткам" options={drinkOptions} multiple
                  onChange={selectDrink} />
                <Allergies />
                <label className="block font-semibold">
                  Есть ли у вас дополнительные пожелания?
                  <textarea name="wishes" rows={2} maxLength={1000}
                    className="mt-2 block w-full rounded-lg border border-gray-300 p-2 font-normal" />
                </label>
              </>
            )}
            {status === 'error' && <p role="alert" className="text-wine">Не удалось сохранить ответ. Попробуйте ещё раз.</p>}
            <button disabled={status === 'saving'} className="action mt-6 w-full font-sans disabled:opacity-60">
              {status === 'saving' ? 'Сохраняем…' : editToken ? 'Сохранить изменения' : 'Сохранить'}
            </button>
          </form>
        )}
      </dialog>
    </>
  )
}

export function GuestSurvey({ guests }) {
  const [bot, setBot] = useState('')

  useEffect(() => {
    fetch('/api/telegram')
      .then(response => response.ok ? response.json() : null)
      .then(data => {
        if (data?.username && /^[a-z0-9_]+$/i.test(data.username)) setBot(`https://t.me/${data.username}`)
      })
      .catch(() => setBot(''))
  }, [])

  return (
    <section>
      <h2>Для нас важно знать</h2>
      <DeclineVisit />
      <EditVisit bot={bot} />
      <div className="flex w-full flex-col items-center gap-6">
        <p>Пожалуйста, ответьте на несколько вопросов, чтобы подтвердить своё присутствие. Ваш ответ очень поможет нам в подготовке к свадьбе.</p>
        <div className="flex max-w-full flex-col">
          {guests.length ? guests.map((guest, i) => <GuestForm key={i} guest={guest} bot={bot} />) : <GuestForm bot={bot} />}
          {bot && (
            <a className="guest-link" href={`${bot}?start=rsvp`} target="_blank" rel="noreferrer">
              <span>Заполнить в Telegram</span>
            </a>
          )}
          <a className="guest-link" href={calendarUrl} download="wedding.ics">
            <span>Добавить в календарь</span>
          </a>
        </div>
      </div>
    </section>
  )
}
