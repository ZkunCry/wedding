import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { GuestSurvey } from "./GuestSurvey";
import "./style.css";
import {
  address,
  date,
  map,
  schedule,
  start,
  venue,
  venueName,
} from "./wedding";

const guests = new URLSearchParams(location.search)
  .getAll("guest")
  .map((name) => name.trim().slice(0, 100))
  .filter(Boolean);
const greeting = guests.length
  ? new Intl.ListFormat("ru").format(guests)
  : "Дорогие гости";
const dateLabel = "10 июля 2027";

function Calendar() {
  return (
    <section>
      <h2>Июль 2027</h2>
      <div className="w-full max-w-[360px] sm:max-w-[420px]">
        <div className="mb-2 grid grid-cols-7 gap-1 text-sm font-medium text-[#9a9a9a]">
          {["Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"].map((day) => (
            <span key={day}>{day}</span>
          ))}
        </div>
        <div className="grid grid-cols-7 gap-1">
          {Array.from({ length: 31 }, (_, i) => (
            <span
              className="relative grid aspect-square place-items-center first:col-start-4"
              key={i}
            >
              {i === 9 ? (
                <time
                  dateTime={date}
                  className="text-wine"
                  aria-label="10 июля, день свадьбы"
                >
                  <svg
                    aria-hidden="true"
                    className="absolute inset-0 w-full"
                    viewBox="0 0 24 24"
                    fill="none"
                  >
                    <path
                      d="M12 23C6 17 1.3 13.7 1.3 8.8A6 6 0 0 1 12 5a6 6 0 0 1 10.7 3.8C22.7 13.7 18 17 12 23Z"
                      stroke="currentColor"
                      strokeWidth="1.34"
                      strokeLinejoin="round"
                    />
                  </svg>
                  10
                </time>
              ) : (
                i + 1
              )}
            </span>
          ))}
        </div>
      </div>
    </section>
  );
}

function Program() {
  return (
    <section>
      <h2>Программа свадьбы</h2>
      <div className="w-full">
        <p className="mb-6 text-lg font-medium text-[#9a9a9a]">{dateLabel}</p>
        <ol className="space-y-4">
          {schedule.map(([time, title]) => (
            <li key={time}>
              <time className="event-time" dateTime={time}>
                {time}
              </time>
              <p className="mt-4 font-semibold text-ink">{title}</p>
            </li>
          ))}
        </ol>
      </div>
    </section>
  );
}

const units = [
  "день дня дней",
  "час часа часов",
  "минута минуты минут",
  "секунда секунды секунд",
];
const plurals = new Intl.PluralRules("ru");
const secondsLeft = () =>
  Math.max(0, Math.ceil((start.getTime() - Date.now()) / 1000));

function Countdown() {
  const [seconds, setSeconds] = useState(secondsLeft);
  useEffect(() => {
    const id = setInterval(() => setSeconds(secondsLeft()), 1000);
    return () => clearInterval(id);
  }, []);

  if (!seconds) return null;
  const values = [
    Math.floor(seconds / 86400),
    Math.floor(seconds / 3600) % 24,
    Math.floor(seconds / 60) % 60,
    seconds % 60,
  ];
  return (
    <section aria-label="До начала свадьбы">
      <div
        role="timer"
        className="grid w-[min(94vw,390px)] grid-cols-4 font-script text-wine sm:w-max sm:gap-6"
      >
        {values.map((value, i) => {
          const forms = units[i].split(" ");
          const form = plurals.select(value);
          return (
            <div
              key={i}
              className="flex flex-col items-center justify-center sm:size-32"
            >
              <span className="text-[min(13vw,54px)]/[60px] sm:text-[90px]/[90px]">
                {value}
              </span>
              <span className="text-[30px]/[42px] max-[360px]:text-[25px] sm:text-[45px]/[48px]">
                {forms[form === "one" ? 0 : form === "few" ? 1 : 2]}
              </span>
            </div>
          );
        })}
      </div>
    </section>
  );
}

function Invitation() {
  useEffect(() => {
    if (
      !("IntersectionObserver" in window) ||
      matchMedia("(prefers-reduced-motion: reduce)").matches
    )
      return;
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          entry.target.classList.add("reveal");
          observer.unobserve(entry.target);
        }
      }
    });
    document
      .querySelectorAll("main > *")
      .forEach((element) => observer.observe(element));
    return () => observer.disconnect();
  }, []);

  return (
    <main>
      <header className="gap-4 sm:gap-[35px]">
        <img
          src="/love-mark.webp"
          alt=""
          width="737"
          height="616"
          fetchPriority="high"
          className="h-auto w-auto max-h-[220px] sm:max-h-[430px]"
        />
        <h1
          aria-label="Настасья и Евгений"
          className="font-script text-[min(18.5vw,72px)]/none font-medium text-ink sm:text-[72px] xl:text-[108px]"
        >
          Настасья
          <span className="mt-1.5 block sm:mt-5">Евгений</span>
        </h1>
        <time
          dateTime={date}
          className="text-[16.56px]/[25.76px] font-medium text-wine sm:text-[22.08px]/[29.44px]"
        >
          {dateLabel}
        </time>
      </header>

      <section>
        <h2 className="text-[43.5px]/[46.4px] wrap-anywhere sm:text-[52.2px]/[58px]">
          {greeting}!
        </h2>
        <p className="text-[15.2px]/[22.8px]">
          Мы женимся и очень хотим, чтобы в этот день вы были рядом. Будем рады
          видеть вас на нашей свадьбе.
        </p>
      </section>
      <Calendar />
      <Program />

      <section>
        <h2>Место проведения</h2>
        <div className="flex w-full flex-col items-center gap-5">
          <img
            src="/venue.webp"
            alt="Белый купол зала «Sfera» и цветочная арка у входа"
            width="767"
            height="520"
            loading="lazy"
            className="h-auto w-full max-w-[560px]"
          />
          <p>
            <span className="font-medium text-ink">{venueName}</span>
            <br />
            {venue}
            <br />
            {address}
          </p>
          <a
            className="action min-w-[200px]"
            href={map}
            target="_blank"
            rel="noreferrer"
          >
            Как добраться
          </a>
        </div>
      </section>
      <Countdown />

      <section>
        <h2 className="text-[39px]/[41.6px] sm:text-[46.8px]/[52px]">
          Отвечаем на ваши вопросы
        </h2>
        <div>
          <h3 className="mb-3 text-xl font-medium text-ink">
            Будет ли дресс-код?
          </h3>
          <p className="max-w-xl text-pretty">
            Дресс-кода нет. Будем рады, если вы выберете однотонный наряд.
            Просим по возможности избегать белого, чёрного и красного цветов.
          </p>
        </div>
        {/* <div>
          <h3 className="mb-3 text-xl font-medium text-ink">Хотите устроить нам сюрприз?</h3>
          <p className="text-balance">Пожалуйста, свяжитесь с нашим ведущим.</p>
          <p className="mt-3 font-medium text-ink">Антон Семионов</p>
          <a href="tel:+79222541928" className="inline-block py-2.5 text-wine underline underline-offset-4">
            +7 (922) 254-19-28
          </a>
        </div> */}
      </section>

      <GuestSurvey guests={guests} />
      <footer className="gap-7 pb-14 sm:gap-9 sm:pb-20">
        <img
          src="/couple.webp"
          alt="Настасья и Евгений держатся за руки под деревом"
          width="854"
          height="1280"
          loading="lazy"
          className="aspect-3/4 w-full max-w-[360px] rounded-t-full border border-wine/60 bg-white object-cover object-[50%_75%] p-2 saturate-75"
        />
        <p className="bg-radial from-white via-white/95 via-55% to-transparent font-script text-[clamp(44px,13vw,84px)]/none text-ink">
          со всей нашей любовью
        </p>
      </footer>
    </main>
  );
}

createRoot(document.getElementById("root")).render(<Invitation />);
