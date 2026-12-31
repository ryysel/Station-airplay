## Unreleased

- Стрит: единая громкость через Luna, пауза штатного плеера и голосовые команды с ожиданием подтверждения. Короткое нажатие «Старт/Стоп» управляет текущим отправителем. После отключения кнопка возвращается прошивке. Поддержка зависит от сборки Luna и модельного пакета YAM v2.
- Стрит: в `fast_audio` сдвиг составляет −1,1 с. При задержке отправителя 1,75 с остаётся 650 мс. В `synchronized` сдвиг по-прежнему нулевой.
- После таймаута отправки кадра плагин повторяет попытку и освобождает подсветку при завершении сеанса. В приёмнике ARMhf каждая команда `FLUSH` повторно очищает аудиовыход.

- Станция 2: в режиме «Обложка и спектр» с выключенным «Спектром PCM» во время воспроизведения вернулась заливка цветами обложки. На паузе и до получения обложки кольцо сохраняет ровную приглушённую подсветку.
- Станция 2: статичная заливка обложки и кадр паузы периодически перезаписываются в `/dev/fb0` (250 мс), иначе LED-экран гаснет через несколько секунд без новых записей; «Лава» обновлялась на 60 Гц и маскировала это.
- Станция 2: после голосовой паузы и продолжения с телефона или из Music Assistant подсветка возвращается к музыке. Статус `Playing` и подтверждение активного потока могут приходить в любом порядке.

- «Лава» на Станции 2: движение пятен возвращено к исходной схеме Station-Music-Light (индивидуальные фазы и скорости каждого пятна); пятна увеличены, движение и смена цвета ускорены, добавлено дыхание яркости, сглаживание `blendFrames` сохранено. Тик анимации 16 мс (60 Гц), покадровый рендер без `fmt.Sprintf` и с переиспользованием буфера пикселей.
- Голосовые команды: неблокирующий `PauseNow` ставится до `ClaimSpeech` и отправки команды отправителю, чтобы штатный плеер Алисы, успевший стартовать во время финального распознавания, не звучал параллельно AirPlay (~0,5–1 с ожидания Luna).
- Контрольный цикл больше не закрывает флаги анимации в начале тика: чтение нативной громкости занимает 250–400 мс и замораживало «Лаву» на большую часть каждого 250 мс интервала. Флаг сплошной заливки выставляется только в ветке индикации (убраны вспышки всей панели).
- Примечание о стоковой матрице и порядке каналов в панели теперь подставляет имя модели колонки из `/api/device` вместо жёстко заданного «Mini 2».
- Голосовые команды: следующий опрос речи больше не закрывает запрос «пауза» или «следующая песня» до ответа Luna. Перед отправкой повторно проверяются клиент и канал управления. Сбой приглушения не отменяет обработку команды. При обращении к Алисе Станция 2 сразу отдаёт ей кольцо.

- Станция 2: при завершении AirPlay `Release` проверяет, перерисовал ли firmware кольцо после возобновления `led-animator`, и гасит оставшийся кадр, если перерисовки не было. Раньше после отключения оставался синий кадр «Лавы».

- В панели появился режим «Лава» на основе эффекта из Station-Music-Light #2. Подсветкой управляет сам AirPlay. Режим по умолчанию не изменился.

- Контрольный цикл ограничивает каждый вызов D-Bus 700 мс, повторяет последнее удачное состояние до 5 с, делает backoff при ошибках и продлевает ducking до чтения состояния приёмника. Зависший `GetControlStatus` перестаёт опрашиваться нарастающими паузами. Третья и последующие ошибки `State` внутри окна кэша теперь возвращаются в цикл, чтобы сработал backoff (до 4 с; во время приглушения время выполнения цикла вычитается из интервала 2 с), при этом кэш продолжает вести индикацию и ducking.
- Classic AirPlay (AirPlay 1): громкость из RTSP применяется к громкости станции; стартовый уровень отправителя при подключении запоминается, а не применяется сразу, чтобы не было скачка громкости. Прямая запись Master через `amixer` с откатом на Luna `/api/volume/set` включена только для Станции 2; на остальных моделях громкость пишет только Luna. Для Станции 2 интервал опроса уменьшен до 250 мс.
- Приёмник: event-канал больше не блокирует главный цикл D-Bus, `GetControlStatus` использует trylock и сообщает клиента Classic AirPlay, восстановление после XRUN передаёт `-EPIPE`, сохранён прежний буфер вывода 0,10 с. После истечения кэша при повторных ошибках освобождается подсветка.

## 2.1.22

Когда на телефоне начинается воспроизведение через AirPlay, станция ставит штатную Яндекс Музыку на паузу. Для этого нужны поддержка и включённая настройка «Штатный плеер» (`native_player`). Простое подключение без воспроизведения музыку не прерывает; после отключения телефона плеер не запускается сам.

Если станция играет версию трека без цензуры, обновите также [Full Music до 0.2.2](https://github.com/ryysel/Station-Music-Light/releases/tag/v0.2.2): он освобождает аудиовыход для потока с телефона. Переход на AirPlay проверен на Мини 2.

## 2.1.21

- Автосохранение параметров панели после паузы ввода. Если другая вкладка уже сохранила изменения, устаревшая запись не применяется; черновик можно скачать перед загрузкой настроек станции.

- Станция 3 (Orion): голос и приглушение, громкость с подтверждением Quasar, обнаружение по основному LAN-адресу. Кольцом и штатной индикацией по-прежнему управляет Алиса.
- Для профиля Orion добавлена совместимость с системами без ARMhf-загрузчика. Проверены холодный старт в Kuyase, отказ при занятом TCP 7000 без остановки его владельца и запуск после освобождения порта.

## 2.1.20

- Панель различает установленное обновление, актуальную версию и ошибку. Если реестр недоступен, AirPlay не останавливается. После сбоя или прерывания установки обновлятор запрашивает повторный запуск служб.
- Диагностический журнал кнопки Алисы в `/tmp` ограничен 128 КиБ и больше не растёт до перезапуска приёмника.
- Настройки панели по-прежнему сохраняются кнопкой «Сохранить». Список моделей и требования к Luna не изменились.

## 2.1.19

- Исправлен частотный LED-визуализатор: FFT с окном Hann измеряет диапазоны,
  а не отдельные тоны. Бас, середина и верх используют одни и те же данные
  анализа; 8 кГц больше не пропадают.
- Анализ идёт на реальной частоте PCM без прореживания до 12 кГц. Проверены
  44,1/48/96 кГц; мощность каналов считается отдельно, поэтому противофазное
  стерео не гасит спектр.
- Все восемь частотных полос участвуют в отрисовке даже на трёх или шести LED.
  Исправлен пропуск полос при отображении на меньшем числе зон.
- Яркость, сохранённая из панели, используется и аниматором, и заливкой,
  и часовым рендерером: старый конфиг больше не возвращает значение 200.
- На Mini / Mini 2 опрос управления ускорен до 100 мс. Новое изменение
  ползунка во время синхронизации не ждёт лишнего чтения громкости;
  подтверждение записи и защита от старых данных телефона сохранены.
- Панель 0.1.2 использует общий `/luna-panel.css`, тему и компоненты Luna,
  без собственного CSS. Сохранены live-индикация подтверждённых кадров,
  тест цветов, пресеты и настройки; нулевые значения не заменяются дефолтами.
- Ошибки helper и отсутствие LED-возможностей показываются явно.
- Требуется **Luna >= 0.2.32**, которая отдаёт общий CSS. Полная ширина вкладки
  и внешняя прокрутка относятся к оболочке Luna, не к пакету AirPlay.

## 2.1.18

- Визуализатор переписан: восемь логарифмических полос вместо четырёх, отдельная
  полоса на каждую зону LED, удержание пиков и спад без «залипания». Полосы
  считаются по реальному PCM, а не по уровню.
- Анимация ускорена до 20 кадров/с, между кадрами добавлено плавное смешивание
  цвета, поэтому переходы обложки и всплески не мигают.
- Эквалайзер больше не делает звук тише: запас ограничен −6 дБ, а пики
  сглаживаются мягким лимитером вместо вычитания суммы всех полос.
- Громкость на оригинальной Mini пишется в контрол `Softmaster`, который
  объявлен в её `/etc/asound.conf`, а не в отсутствующий `Master`.
- Анализатор и LED больше не зависят от формата прошивочного PCM: захват
  закреплён как S16_LE stereo, неполные кадры FIFO сохраняются между чтениями.
- Панель показывает последний подтверждённый кадр LED с номером и возрастом,
  без зацикленного повтора и без ложного «выключено».
- AArch64-приёмник исключён из пакета `yandexmini`: на этой модели он не
  запускается.

## 2.1.17

- Экспериментальный аудио-EQ больше не блокирует запуск. Если на колонке нет
  `aplay` (оригинальный Мини) или частота профиля не 44,1/48 кГц, EQ обходится,
  приёмник стартует на прямом ALSA, а в лог пишется предупреждение. Сохранённые
  настройки не меняются. Именно из-за этого на Мини после включения EQ
  переставали запускаться приёмник и вся индикация, хотя панель работала.
- Панель и LED-индикация от этого EQ не зависят и запускаются как раньше.

## 2.1.16

- Реестр теперь берёт описание пакета из `plugin.toml`, а не из отдельной
  строки сборщика: каталог показывает перечень возможностей, а не «приёмник,
  панель и helper». Функциональных изменений нет.

## 2.1.15

- Описание пакета в реестре и в манифесте переписано: перечислены основные
  возможности (AirPlay вместе с Алисой, синхронная громкость, мультирум,
  LED-спектр и эквалайзер, цвета обложек, часы, веб-панель без перезапуска).
  Функциональных изменений нет.

## 2.1.14

- Кнопка «Обновить AirPlay» больше не ломает панель, если нажата на последней
  версии. Раньше скрипт останавливал панель и приёмник, `yam install` отвечал
  «already installed», и обратно включался только приёмник — пункт панели
  пропадал из Luna. Теперь helper (0.1.3) сначала сравнивает установленную
  версию с той, что предлагает реестр, и при совпадении ничего не трогает.
- После любой попытки установки возвращаются и приёмник, и панель, даже если
  установка не удалась.
- Громкость: шаг 6 % вместо 5 %. У 16-ступенчатого слайдера AirPlay каждое
  положение теперь попадает в свою ступень (на Мини пропадало изменение между
  2-м и 3-м уровнем). Станция округляет запись до своей сетки 5 %, поэтому
  соседние ступени остаются различимыми.
- LED-эквалайзер меняет только яркость: один цвет на всё кольцо (цвет обложки,
  иначе тёплый белый), полосы задают яркость своих зон. На 6 LED это по 2 на
  полосу, на 3 — по 1, на 24 — по 8. Выбор эквалайзера включает спектр, даже
  если галочка «Спектр PCM» снята — раньше поэтому он «не работал».
- Панель: блок сохранения перенесён вправо и стоит вертикально (кнопки
  столбиком); на узком экране возвращается обычным блоком.

## 2.1.13

- Громкость на Мини: шаг 10 % → 5 %, как у самой станции. Шестнадцать
  положений слайдера AirPlay больше не склеиваются в одну ступень (жалоба
  «между 3-м и 4-м уровнем ничего не меняется»). Нативную громкость не
  убирали: она и синхронизирует станцию, Алису, кнопки и ползунок.
- Цвета: на цветных обложках доминирующий белый или кремовый кластер больше
  не заливает кольцо белым — берётся самый населённый насыщенный кластер;
  насыщенность поднята с +22 % до +30 %.
- Белый на LED теперь `#FF6666`: все три канала на полную дают вымытый белый.
- Визуальный эквалайзер на кольце: режим «бас / середина / верх», свой цвет
  каждой полосы и интенсивность; настройки — в веб-панели.
- Панель: масштаб 85 %, плашка несохранённых изменений вертикально справа,
  ссылка на Luna убрана. Сохранение применяет цвета, яркость, точки и режим
  эквалайзера сразу, без перезапуска; аудио-EQ и режим задержки — после
  перезапуска.

## 2.1.12

- Лайт: громкость AirPlay теперь применяет приёмник. На прошивке
  `0.369.1.46.4778262442.20261013.297` ни логический уровень Quasar, ни ALSA
  `Master` не слышны на `dmix`-пути AirPlay: прямой тест при 100% и 5% звучал
  одинаково, а штатная музыка Алисы гасится внутри `maind`. Пакет цели
  `yandexmicro` выпускается с `native_volume: false`, поэтому
  `ignore_volume_control` не ставится и ползунок отправителя масштабирует
  shairport. Кнопки станции и Алиса во время AirPlay-сессии поток не меняют.
  Подробности и ограничения — в [отчёте](docs/validation/LITE_20261116.md).
- Требуется `yam/luna >=0.2.29`: перезапуск демона после установки
  сохраняет его аргументы ([PR #41](https://github.com/nyakokitsu/luna/pull/41)),
  а нативная громкость Лайта выбирается по device-tree
  ([PR #43](https://github.com/nyakokitsu/luna/pull/43)). Если Luna старше,
  сначала `yam install yam/luna`.
- Существующие конфигурации Лайта получают этот флаг миграцией
  `native_volume true → false` (версия умолчаний 4), если владелец не менял
  поле. Голос, ducking, индикация и native player не затрагиваются.
- Проверено на живой колонке: звук и mDNS, нативный `VolumeSet` с ACK и
  зеркалом в ALSA, ползунок через софтверную громкость приёмника. Тесты Go
  выполнены ARMhf-бинарником на самой станции, матрица пакетов — на хосте.

## 2.1.11

- Кнопка обновления теперь останавливает и панель, а не только приёмник. Luna
  держит общий flock на `/tmp/yam/yam.lock` для любого запущенного плагина из
  YAM-пакета, включая Lua-панель, поэтому в 2.1.10 `yam install` из кнопки
  упирался в `another yam transaction is running`, если панель была открыта.
- Обновление с 2.1.10 — установка пакета; кнопка исправлена в helper `0.1.2`.

## 2.1.10

- Тёмная обложка с видимым рисунком больше не гасит LED. Раньше цвет брался
  по самому населённому кластеру, а у обложки «чёрный фон + белые штрихи» это
  фон: индикация выключалась целиком. Теперь, если доминирующий кластер почти
  чёрный, берётся самый населённый видимый кластер. Полностью чёрная обложка
  по-прежнему выключает подсветку.
- Чёрная точка по умолчанию — серый `#808080` вместо тёмно-фиолетового
  `#8C4CD9`; у кого сохранено своё значение, оно не меняется.
- Оригинальная Mini: чёрная обложка даёт слабое серое свечение (floor 0.07)
  вместо полной темноты.
- В панели появилась кнопка «Обновить AirPlay»: она останавливает приёмник,
  ставит свежий пакет из реестра и возвращает всё в работу. Ручной `yam install`
  при работающем приёмнике не нужен — YAM больше не упирается в лок Luna.
- Обновление с 2.1.9 — обычная установка пакета или кнопка в панели.

## 2.1.9

- Панель `airplay.panel` включается сразу после установки и больше не ждёт
  запуска приёмника. Раньше она включалась только после `enabled and started
  airplay.airplay-luna`, поэтому при нерабочем приёмнике (glibc, занятый порт,
  нехватка библиотек) страница не появлялась вовсе.
- Если колонку перезагрузили до того, как фоновый процесс успел всё включить,
  панель всё равно остаётся доступной: она включается первым шагом, до цикла
  запуска приёмника.
- В README добавлено предупреждение: при работающем AirPlay Luna держит общий
  flock на `/tmp/yam/yam.lock`, и `yam install` отказывает с `another yam
  transaction is running`. Перед установкой или обновлением пакет надо
  останавливать, иначе версия не применяется.
- Обновление с 2.1.8 — обычный `yam install airplay/airplay-luna` при
  остановленном приёмнике.

## 2.1.8

- Один пакет вместо трёх: `airplay/airplay-luna` 2.1.8 содержит приёмник,
  helper команд и веб-панель `airplay.panel`. Отдельные `airplay/panel` и
  `airplay/panel-command` больше не публикуются; пакет объявляет их в
  `conflicts`/`replaces`.
- Требуется `yam/luna >=0.2.28` — Luna, которая принимает пакет с несколькими
  плагинами, разрешает компонент к владельцу payload и отдаёт Lua-страницу
  из пакета.
- Веб-панель: `http://<ip>:8099/web/airplay.panel`. Превью подсветки,
  цветовые точки обложки, пресеты и настройки; helper запускается только
  запросом страницы и не стартует сам.
- В приёмник добавлена точечная таблица цветов обложки: разные участки
  картинки дают разные цвета вместо одного усреднённого.
- Оригинальная Mini получает все накопленные фиксы: при недоступном
  Quasar volume-manager громкость пишется напрямую в ALSA Master (чтение
  по-прежнему через Luna), контрольный тик 250 мс вместо 500, а тёмные
  цветные обложки больше не считаются чёрными и не гасят логотип.
- Панель и helper получили релизные версии `0.1.0` вместо `-test`;
  отдельного пакета панели больше нет.
- Зависимость и профили моделей не менялись по смыслу; обновление с 2.1.7 —
  обычный `yam install airplay/airplay-luna`.

## 2.1.7

- Оригинальная Mini снова запускается на своей прошивке: её glibc 2.23
  старше, чем требуют `dbus-daemon`, `nqptp` и `shairport-sync` (2.25–2.29).
  Пакет для `yandexmini` несёт приватный `ld-linux-armhf.so.3` и libc 2.36
  и запускает через них свои дочерние процессы; системная `/lib` и остальные
  модели не затрагиваются. Причина — удаление второй libc в 2.1.5 без
  проверки оригинальной Mini.
- Логотип оригинальной Мини красится на полной яркости: его шесть зон работают
  на штатном токе драйвера SN3236, и тёмная обложка, поднятая только до порога
  45%, выглядела недодержанной — трасса шины I²C показывала кадры
  `0x45`–`0x67`. Теперь тёмная обложка поднимается до верха диапазона и
  тёмно-красная приходит как `#FF0000`; остальные модели сохраняют
  `solidMinValue`.

- Пакет `pickle` (Mini 3 Pro) снова содержит исполняемый AArch64-приёмник;
  сборщик проверяет права запуска и полное совпадение payload с хешами
  манифеста и останавливается на неполном архиве.
- Задержка по умолчанию остаётся `-1.7` с; режим `synchronized` выбирается
  после обновления Luna. Калибровочная панель и эквалайзер —
  экспериментальные, выключены по умолчанию и требуют Luna с поддержкой
  панели; на официальной 0.2.26 приёмник работает как раньше.
- Зависимость не меняется: `yam/luna >=0.2.26`.

## 2.1.6

- Кольцо плавно перетекает между обложками: новая обложка въезжает за 300 мс
  по smoothstep вместо мгновенной смены цвета. Работает на всех моделях с
  кольцом или логотипом, включая сплошную индикацию на паузе и подключении.
- Лайт 2 показывает чёрную обложку тёмно-фиолетовым свечением, как Станция 2.
  Обложки, сохранённые не в `#000000`, а в `#010101`–`#141414`, больше не
  вымываются в серо-белый: порог чёрного — max(R,G,B) < 0.08.
- Зависимость и профили не меняются: `yam/luna >=0.2.26`. Нативная громкость
  Станции 2 остаётся на стороне Luna
  ([PR #37](https://github.com/nyakokitsu/luna/pull/37)).

## 2.1.5

- Пакеты `.yampkg` собираются `zstd -19` с окном 1 МиБ: тот же payload,
  архив меньше примерно на 0,65 МБ.
- Runtime-бинарники (`shairport-sync-ap2`, `dbus-daemon`, `avahi-daemon`,
  `dbus-send`, `nqptp`) упаковываются UPX 5.2.1 только в архиве
  (`--slim-runtime`); установленный размер Mini 2 снижается с 11,3 до
  5,7 МБ.
- Убрана вторая libc: `libc.so.6`, `ld-linux-armhf.so.3`, `libm`, `libdl`,
  `libpthread`, `librt`, `libresolv` и `libgcc_s` больше не поставляются.
  D-Bus, libplist, nqptp и avahi-namespace пересобраны под glibc ≤2.28.
- Убраны `libmount`, `libblkid`, `libselinux`, `libpcre2` и пакетная
  `libasound.so.2`: приёмник использует ALSA прошивки, не перечисляет
  монтирования и не работает с SELinux.
- Shairport Sync обновлён до 5.6.3; патчи управления перебазированы.
- Оригинальный Мини (`yandexmini`, `YandexStationMini`) получает полное
  shared-управление: голос, двустороннюю громкость, ducking, индикацию и
  native player через пакетный D-Bus. Кнопка Алисы выключена: хост не
  объявляет этот транспорт.
- Индикация Мини идёт на шесть зон RGB-логотипа (`led.logo.rgb`,
  `led.logo.6`); `supportedLEDCount` читает логотип наравне с кольцом.
- Сплошная индикация берёт цвет обложки вместо фиксированного бирюзового:
  до шести кластеров распределяются по зонам, тёмный оттенок поднимается до
  порога видимости, белый и серый остаются нейтральными. Обложки
  запрашиваются при включённом `leds`, а `spectrum` выбирает только
  PCM-анимацию.
- Обложка принимается через 200 мс (было 500), сплошной кадр
  перерисовывается раз в 500 мс (было 3 с).
- Декодер TIFF: Apple присылает обложки как `cover-*.tif`, раньше такой файл
  не декодировался и цвет не появлялся.
- Громкость остаётся за Luna на всех моделях. Прямая запись в ALSA `Master`
  не обновляет логический уровень Quasar на Мини 2, Станции 2 и Лайт 2, из-за
  чего ползунок телефона откатывался к прежнему значению. Тик управления
  остаётся 500 мс; окно после смены громкости — 2 с.
- Все модели играют на 0,1 с буфера и с `latency_offset = -1.7`: старт и
  возврат из паузы заметно короче. Синхронизация мультирума с другими
  AirPlay-приёмниками этим отдаётся; если ссылка не успевает, смещение нужно
  уменьшить.
- Индикация перерисовывается и во время активного сеанса, а не только в
  трёхсекундном окне после речи Алисы: смена трека сразу меняет цвет.
- Существующий `airplay-controls.json` мигрируется один раз: на Станции 2
  включаются `leds` и `spectrum`, на Мини — голос, ducking, индикация и
  native player, если значения остались заводскими. Изменённое вручную не
  перезаписывается.
- Требуется Luna 0.2.26+.

## 2.1.4

- Show the dominant album-artwork colour and the real PCM spectrum on every
  controlled RGB ring. Station 2 and Station 3 keep their native big-screen
  indication and never receive artwork frames.
- Keep greys, white and cream neutral, turn a black cover off instead of
  inventing a tint, and let each model apply its own white balance. Mini 2
  uses the stock `red` profile and the BGR pre-swap; Lite 2 uses no matrix.
- Add a per-model colour check guide, an anonymised calibration panel, an
  issue template, and a guide for preparing colour fixes as PRs.
- Detect Luna's `led.calibration.v1` and `led.color.logical-rgb.v1`
  capabilities: on Luna 0.2.26+ the station applies the stock Mini 2 matrix and
  logical RGB, and the plugin stops double-correcting. Older Luna keeps the
  plugin-side fallback.
- The package description now states the required Luna version
  (`Требует Luna 0.2.26+.`). The YAM v2 builder takes it from `plugin.toml`
  and refuses a manifest whose description omits it.
- Add shared AirPlay clock visualization to clock-equipped Light 2 and Mini 3,
  and extend the Midi visualizer. Choose alternating wave/time, continuous
  wave, or native time, and a centered or bottom-up wave.
- Preserve native volume and Alice display priority. On supported hosts,
  continuous wave temporarily hides native time and restores its preference
  when AirPlay releases the display. Pausing briefly shows `PAUS`.
- Keep native volume in sync on Light 2, including 5% sender volume steps
  and immediate feedback from the confirmed station level.

## 2.1.3

- Retain the 10% sender-to-station volume write grid and exponent-0.8
  loudness curve, with inverse feedback and native 5% observations.
  This already shipped in 2.1.0; 2.1.3 adds explicit release-contract
  regression coverage, not a second volume implementation. See
  `docs/validation/VOLUME_STEP_213.md` for scope and examples.
- Enable shared controls for Mini 3 (`bergamot`, `yandexmini3`): voice
  transport, native volume, speech ducking, LED indication, native player and
  Alice-button pause/resume. Mini 3 Pro (`pickle`) stays audio-only.
- Require `yam/luna >=0.2.25`. Luna 0.2.25 selects the native Quasar volume
  backend by the exact `yandex,bergamot` device-tree entry, not by the firmware
  build string. A build that does not acknowledge the write still falls back
  to ALSA; only the tested firmware was qualified on hardware.
- No changes to audio, the 10% volume curve or the disabled custom LED
  indication. See `docs/validation/MINI3_20261107.md` for validation and
  limits.

## 2.1.2

- Fix `station-airplay --version` still reporting `2.1.0` in the 2.1.1
  packages. The supervisor version now follows `plugin.toml`; CI fails when the
  embedded version string and the package version disagree.
- Fix clean-install auto-enable. On hosts where Luna has no `settings.toml`,
  the postinstall now creates it before setting `allow_plugin_binaries`, so the
  plugin starts without a manual enable.
- The Mini 3 Pro (`pickle`) package was exercised on the kuyase emulator:
  installation, Luna 0.2.24, plugin start, the AArch64 receiver and RTSP
  `:5000`. Live sound, microphone, button and multiroom remain NOT_RUN.
- No changes to audio, the 10% volume curve or the disabled custom LED
  indication.

## 2.1.1

- Add a Mini 3 Pro (`pickle`) `.yampkg` built from the Mini 3 base with the
  AArch64 receiver and `libplist`; it stays audio-only while AArch64 shared
  controls remain unqualified.
- Add a reproducible per-target `.yampkg` builder
  (`scripts/package_yampkg.py`) with a canonical launcher/config matrix
  (`release/yampkg/`). This release passes `--controls-config` for Midi and
  Mini: Midi gets voice, ducking, volume and the Alice button; Mini keeps the
  volume-only profile instead of silently starting audio-only.
- Fix Midi startup on firmware without a system Avahi account or D-Bus policy
  by using a private D-Bus and isolated Avahi environment.
- Move Midi to the shared ALSA lifecycle with the firmware library and a
  96 kHz output matching its native mixer. Remove the separate FIFO/aplay
  playback path; keep an independently drained PCM copy for the visualizer
  so slow display updates cannot block audio.
- Enable shared controls on Midi: voice commands, speech ducking, bidirectional
  station volume and the optional Alice-button Play/Pause shortcut. Keep the
  Midi visualizer and release its display and ring when playback stops or
  Alice needs them. Controls require the launcher to pass a configuration file.
- Advertise Midi as `Yandex Midi AirPlay`, with the room supplied by Luna.

## 2.1.0

- Shared controls on Luna hosts now use the Luna runtime API: native-player
  pause/release and Alice-button events. The stock Quasar CLI remains the
  fallback on older hosts. A native-player release is not sent before a
  possible lease is acquired, and button polling starts only while a sender
  is live.
- The sender's volume slider is mapped to the station with a 0.8 curve and
  10% steps, and feedback uses the inverse curve. Station readings keep their
  native 5% grid so a handoff does not raise the station by one step.
- Luna is the only volume owner on Luna hosts, including configurations left
  by the old package backend. The package mixer remains for legacy YAM hosts.
- The original Mini (`yandexmini`) runs its packaged D-Bus profile in
  volume-only mode: the sender's slider controls the station, while voice,
  ducking, indication, native player and the Alice button stay off. If Luna
  cannot expose the volume endpoint, the Mini keeps playing audio-only.
- New narrow permissions `media.native` and `input.alice`; the package now
  requires `yam/luna >=0.2.24`.
- No LED, spectrum, artwork or pause-colour changes are included.

## 2.0.9

- Keep Luna as the station-volume owner on every board. The old automatic
  choice fell back to the direct ALSA mixer for the whole boot when the first
  `/api/volume` write took longer than 800 ms, which happens while Quasar and
  mediad are still publishing their IPC on a cold start. On Station 2 and
  Lite 2 writing `Master` does not update Quasar's logical level, so the
  sender's slider did not change the audible volume even though `amixer`
  reported success. The mixer is now a per-call fallback while Luna is
  failing, and Luna is retried every three seconds.
- No other behaviour changes.

## 2.0.8

- Station 2, Mini 2 and Lite 2 now ship `native_player` and `alice_button`
  enabled in the seeded controls template. Previously the launcher had to
  probe `/api/device` and the stock Quasar CLI at first start; if that probe
  raced Luna or failed, `alice_button` stayed off even on a qualified model.
  The runtime still disables either flag when the CLI, voice or keypad is
  missing, so emulators and audio-only models keep working.
- No other behaviour changes.

## 2.0.7

- Fix the Mini 3 (`bergamot`) package. Luna identifies the device as
  `yandexmini3`, but the plugin manifest listed only `bergamot`, so Luna
  rejected the package with "package is incompatible: requires model
  [bergamot], detected yandexmini3". The profile and the manifest now accept
  both ids. Found on the kuyase Mini 3 emulator; the same Luna model id is
  reported on the real speaker.
- No other behaviour changes.

## 2.0.6

- The supervisor reports 2.0.6 and `plugin.toml` ships 2.0.6. The 2.0.5
  registry artifacts were built before the version bump and still reported
  2.0.4 internally, so this patch release supersedes them.
- Mini (`yandexmini`) is audio-only again. 2.0.5 accidentally shipped the
  shared-controls config for it; the model is not qualified, so its launcher
  now passes `--shared-audio` only, as in 2.0.4.
- No behaviour change for the other models. The registry targets and the rest
  of the package contents match 2.0.5.

## 2.0.5

- Station Street (`mango`) support: a new audio profile with shared audio,
  voice control, ducking and LED indication. The 4-LED ring and 3-logo
  topology is addressed through the station's sysfs entries, and ring count
  is discovered from `led.ring.N`, so four-LED rings no longer fall back to
  the three-LED path. Native volume and native player stay off; the Alice
  button is disabled because the input device is not qualified.
- The arch gate compares the kernel architecture through `uname` instead of
  the Luna binary. An armv7 Luna on an aarch64 kernel (Station Street) is now
  accepted instead of blocking the receiver.
- `yam/luna >=0.2.20` is now a package dependency. The registry stores
  dependency metadata once per version, not per target, so the published
  2.0.5 version requires Luna on every target even though the artifact
  manifests for `orion`, `yandexmidi`, `yandexplum` and `mango` only
  recommend it. On those four a fresh install waits for a Luna release with
  their artifacts (or platform aliases); devices that already run Luna
  >=0.2.20 install normally because the installed version satisfies the
  dependency.
- Station Street ships with the autostart postinstall hook, so a fresh
  install enables and starts the plugin without the Luna app.

Station Street was qualified on the emulator only: installation, autostart,
voice controls and the exact LED frames the receiver sends were verified
through Luna's runtime API. The emulator has no AirPlay sender, so real
playback, microphone and physical LEDs remain unverified.

## 2.0.4

- The install hook speaks JSON to the Luna API. A stock Luna rejects a form
  POST with 403, which the 2.0.3 hook could only interpret as "Luna is not up"
  and retried for 20 minutes.
- The hook turns on `allow_plugin_binaries` through `/api/settings` when Luna
  answers `binary execution disabled by administrator`. A stock build ships
  the flag off, so the plugin could never start on a fresh install.
- A model without a qualified control profile degrades to audio-only instead
  of refusing to start. On the original Mini the plugin exited immediately
  with "shared controls for the original Mini packaged D-Bus profile are not
  qualified", leaving a dead service; Midi, Station 3 and Mini 3 hit the same
  path. AirPlay keeps working, voice and station volume stay off.
- The package description is Russian and lists what the receiver does: shared
  audio with Alice, voice control, sender volume, multiroom, indication and
  autostart.
- `yam/luna` is a recommendation, not a dependency. The registry has no Luna
  artifact for `yandexmidi` or `orion`, so the hard dependency left a Midi or
  Station 3 unable to install the package at all, even though the device runs a
  suitable Luna. Verified on the bench: both platforms install now.
- The install hook no longer relies on the API to allow binary plugins. Device
  wget is BusyBox and cannot issue a PUT, so the worker falls back to writing
  `allow_plugin_binaries = true` into Luna's `settings.toml` and restarting
  Luna with its own command line. Verified on a BusyBox guest.

## 2.0.3

- The install hook detaches its worker with `setsid`. YAM ends the postinstall
  in its own process group, and a plain `( ... ) &` child died with it: the
  package was installed, the plugin stayed disabled. Reproduced on a live
  speaker — a `setsid` worker survives the session, a plain child does not.
- The worker retries for about 20 minutes and reports success only after the
  receiver process is actually up. If Luna never answers it says so
  instead of claiming the enable was saved.
- README documents multiroom with the 2026-10-27 four-speaker acceptance and
  its limits, and states that the group volume bridge is deliberately off.
- Registry publishing validates every target before uploading anything, so a
  target the registry rejects can no longer leave a half-published version.

## 2.0.2

- The install hook no longer waits for Luna while YAM holds the transaction
  lock. It schedules the enable in the background and returns immediately, so
  `yam install airplay/airplay-luna` cannot hit YAM's 60-second postinstall
  timeout and roll back on a busy station.
- Registry artifacts also carry the YAM platform ids for the aliased boards
  (`yandexplum`, `yandexmidi`), so a Lite 2 or Midi can resolve the package
  from the registry directly. Station 3 keeps the canonical `orion` target.
- Verified on the live fleet: Station 2, Mini 2 and two Lite 2 speakers.

## 2.0.1

- Controls are on by default: `ducking` joins `voice`, `native_volume` and
  `leds`. The launcher enables `native_player` and `alice_button` on stock
  firmware where the Quasar CLI and the Alice keypad are present; emulators
  and modified firmware keep the safe subset.
- The controls preflight degrades an unavailable optional feature instead of
  refusing to start. A stale `airplay-controls.json` or a board without
  Quasar still gets a working AirPlay receiver, with a log line saying which
  feature was disabled.

## 2.0.0

First release of the standalone fork.

- Install as `airplay/airplay-luna` from the YAM v2 registry. Luna is pulled in
  as a dependency and a package hook enables the plugin, so a fresh station is
  one command with no manual step in the web UI.
- Voice control is enabled by default on every profile that ships shared
  controls (Station 2, Mini, Mini 2, Lite, Lite 2). The Mini launcher was
  audio-only in the source package and now passes `--controls-config` too.
  Midi, Station 3 and Mini 3 stay audio-only until controls are accepted
  there.
- Station volume is owned by Luna through `/api/volume`, with a direct ALSA
  write when Luna's volume manager is not listening.
- Native D-Bus client: the private bus is tried first, then the system bus, so
  `dbus-send` is no longer required (Mini, Station 3, Midi).
- README rewritten for the fork; upstream pull requests retired.

## 1.4.13

- Handle receiver-confirmed AirPlay 2 attachment before audio starts: inherit
  native volume and show connected indication without waiting for playback.
  Always query the existing GetControlStatus API; its live principal event
  client is authoritative over stale/empty classic Client metadata. Classic
  Available alone does not create a connected session.
- Station 2 framebuffer output is cooperative: retain one descriptor, read
  before painting, do not periodically rewrite an already displayed frame,
  yield to foreign frames/clears, debounce return after native animation, and
  clear only our own exact frame on stop. No suspension of platformd/Quasar.
- Station 2's connected/not-playing state uses the existing dim paused frame;
  sysfs models keep their existing ring colour. Alice speech/volume gates stay.
- Owner live-tested all four on 1.4.12; remaining reported issues were delayed
  handoff/indication until playback and Station 2 native/AirPlay LED contention.
  Do not count that as acceptance of this new build or of Station 2 LED output.

## 1.4.12

- Native volume is the initial source of truth on AirPlay activation: publish
  the current station level to the sender instead of only saving a baseline.
  Wait for its control channel and volume acknowledgement; stale phone
  metadata during handover cannot raise or overwrite native Alice volume.
- Clear pending sender-volume acknowledgements when playback becomes inactive.
  No saved-volume restoration on disconnect/stop: Alice keeps the final native
  level selected during AirPlay. Existing two-way synchronization is retained.
- Regression tests cover initial native/mute/max levels, delayed DACP, sender
  failures/timeouts, genuine phone changes, sender change, pause/resume,
  disconnect/shutdown persistence and feature opt-out.

## 1.4.11

- One embedded exact transport dictionary generates the YAM manifest allowlist.
  All synonyms, including skip/скип/скипни, are declared, not silently removed
  to fit 32 entries. Requires YAM with bounded expanded policy (8192 maximum).
- Russian/English pause, resume, next, previous and restart variants plus
  finite polite/transport wrappers. Punctuation uses YAM-compatible normalization.
- Tests check every declared phrase against its handler, no undeclared entries,
  all dictionary variants with Alice prefix, and negative/unrelated/compound
  requests. No global Quasar rules or keyword matching.
- Owner accepted 1.4.10 previous/restart semantics on Lite 2 .196.

## 1.4.10

- Voice previous-track phrases send Previous twice, 350 ms apart. Repeat/start
  again phrases send Previous once, not repeat mode. The second command is
  cancelled if the sender changes/disconnects or the event is cancelled.
- YAM permits only 32 declared phrases: prioritize Russian previous/restart
  variants alongside core pause/resume/next commands. Wider service synonyms
  remain subject to this exact manifest allowlist.
- Owner accepted 1.4.9 on Lite 2 .196: button, voice and indication work.
- Sender behaviour near the start of an item remains sender-dependent: two
  Previous commands can skip two items. No position-aware guarantee is made.

## 1.4.9

- Короткое нажатие, поставившее AirPlay на паузу, теперь оставляет сессию
  активной: индикация продолжает гореть, а голосовая команда «продолжить»
  перехватывается и возобновляет отправителя, а не запускает музыку Алисы.
  Раньше после нажатия `active` сразу становился false, кольцо гасло, а
  голосовой транспорт не срабатывал.
- В таблицу команд добавлены «продолжить», «продолжить музыку», «продолжаем»,
  «продолжим», «возобновить», «поставь на паузу», «давай дальше» и другие
  естественные формулировки.
- Список `[commands].phrases` в манифесте синхронизирован с таблицей команд.
  YAM выдаёт разрешение на перехват только для объявленных фраз, поэтому
  недекларированные варианты (в том числе «продолжить») раньше не
  перехватывались и доставались Алисе.
- При голосовом возобновлении/переключении штатный плеер ставится на паузу
  сразу, не дожидаясь следующего тика; окно рукопожатия остаётся 12 с.

## 1.4.8

- Исправлено подавление штатной музыки после короткого нажатия: окно
  подавления запускалось с контекстом одного события управляющего цикла и
  завершалось сразу после возврата обработчика (в журнале `suppression: ended`
  через 20 мс). Теперь окно живёт свои 8 с и не зависит от таймаута события;
  останавливают его только истечение окна и `releaseNative`.
- Диагностический журнал `/tmp/station-airplay-button.log` дополнен фазами
  речи, результатами голосового транспорта, подавлением по голосу и кадрами
  индикации, чтобы разбирать поведение без пересборки.

## 1.4.7

- Кнопка Алисы действительно подавляет штатную музыку Quasar. Сервис
  наследует каталог библиотек пакета (`LD_LIBRARY_PATH` с более новым glibc для
  shairport/avahi), а штатный CLI — это shell-скрипт
  `/system/vendor/quasar/q`: загрузчик `/bin/sh` падал с
  `GLIBC_2.35 not found` ещё до того, как скрипт выбирал библиотеки Quasar.
  Поэтому `Player Pause` не доходил до проигрывателя: AirPlay вставал на паузу,
  а короткое нажатие запускало музыку Алисы.
- CLI теперь запускается с системным окружением без `LD_LIBRARY_PATH` и
  `LD_PRELOAD` (как `aplay` в pipe-бэкенде); скрипт сам задаёт путь библиотек
  для `maind`.
- Окно подавления после нажатия увеличено до 8 с, чтобы перекрыть передачу PCM
  от shairport к штатному проигрывателю.
- Добавлен ограниченный диагностический журнал кнопки
  `/tmp/station-airplay-button.log` (несколько строк на нажатие).
- Регрессионный тест: окружение CLI не содержит библиотек пакета.

## 1.4.6

- Необязательная кнопка Алисы как пауза/продолжение AirPlay теперь доступна не
  только на Mini 2: квалифицированы `yandexmini_2`, `yandexplum` (Lite 2) и
  `yandexstation_2` (Station 2).
- Устройство ввода больше не ищется по имени `sar0_pad0`. Все четыре модели
  сообщают кнопку Алисы одним и тем же кодом `KEY_ALICE` (582), поэтому узел
  `/dev/input/event*` выбирается по битовой карте `EVIOCGBIT(EV_KEY)`. Это
  снимает зависимость от имён `aw933xx`, `aw9610x`, `midi_touch` и от
  нестабильных номеров event-узлов; отсутствие или неоднозначность узла —
  ошибка запуска, а не чтение чужого устройства.
- Предполётная проверка тоже читает `/dev/input`, а не `/sys/class/input`, и
  разрешает флаг только для перечисленных моделей.
- Поведение прежнее: чтение только на чтение, короткое нажатие 30–600 мс при
  живом AirPlay-клиенте, длинное нажатие и диалог Алисы не затрагиваются.

## 1.4.5

- Необязательный флаг `alice_button`: короткое нажатие кнопки Алисы ставит на
  паузу и возобновляет текущего AirPlay-отправителя. Штатная музыка Quasar
  подавляется ограниченным окном через CLI `o`, транспорт — DACP
  `Pause`/`Play`. Без активной сессии кнопка работает штатно.
- Флаг требует `native_player` и проверяет наличие клавиатуры на старте.

## 1.4.4 (расширение поверх main)

- Яндекс Станция Мини 3 (`bergamot`): shared-профиль, ARMhf receiver 5.6.2, общий PCM `speakers` 48 кГц/S16_LE, Алиса сохраняется, mDNS-хост `YandexMini3-<serial>`, иконка HomePod mini. Часы и RGB не занимаются. YAM не узнаёт `yandex,bergamot` и схлопывает `yandexmini_3` в модель Мини первого поколения `yandexmini`, поэтому стабильный id задаётся в `device.toml` как `bergamot`.

- После отключения питания Mini 2 не прошла 10-секундную проверку API
  приёмника, хотя Avahi и сам приёмник уже были запущены. Проверка управления
  теперь использует общее ожидание до 60 с и сообщает последнюю ошибку API;
  устранение сбоя требует повторной холодной загрузки точного пакета.

- Проверки готовности приватного D-Bus, Avahi и nqptp ждут до 60 с,
  учитывают отмену и завершение дочерних процессов; ошибка называет этап
  и последнюю причину вместо общего таймаута. Зависимости не менялись.

- Точный профиль Mini 2 (`yandexmini_2`): ARMhf, штатный PCM `default`, иконка
  HomePod mini; Алиса продолжает работать.
- Явный `--shared-audio` для Лайт 2 (`plum`, `yandexplum`): общий PCM `speakers`
  без часов и RGB, даже если YAM сообщает сегментные часы. Профиль по умолчанию
  (`plug:dmix_spk` с часами и 3 RGB) не изменён; без сегментных часов выбирается
  общий профиль без UI. Неизвестные модели по-прежнему отклоняются.
- Необязательная общая метка YAM `room` добавляется к имени общего приёмника;
  обрезка по границе UTF-8 в пределах лимита DNS; управляющие символы и
  некорректный UTF-8 отклоняются. Без поля имя прежнее.
- Регрессионные тесты профилей и комнат; обновлены проверки модели в пакете.
- CI собирает оба supervisor, упаковывает статический ARMv7 проверенным UPX
  5.2.1 и проверяет единственный пакет; убраны нерабочий смешанный шаг и
  устаревшие проверки OpenSSL.
- Пройдены lifecycle/discovery на Mini 2, двух Lite 2 и Station 2; живая
  приёмка звука, multiroom, переподключение и холодная загрузка — за владельцем.
- Опциональный слой управления (`--controls-config`): голосовой транспорт через
  мост речи YAM, кнопки отправителя через штатный DACP, двусторонняя нативная
  громкость через station-volume, потоковое приглушение с возобновляемыми lease
  и ограниченная индикация, включая framebuffer Станции 2.
- Переиспользованы существующий supervisor, DACP и station-volume: нет второго
  менеджера, глобального `LD_PRELOAD`, патча Quasar и замены системного ALSA.
- Пакет включает opt-in управления по умолчанию: `permissions` с `ipc.speech` и
  `commands`, `args` с `--shared-audio --controls-config
  ../../airplay-controls.json` и список `[commands].phrases`. Пропавший файл
  конфигурации отключает управление с предупреждением, а не роняет приёмник.
- Готовность нативной громкости на холодной загрузке проверяется с
  ограниченным ретраем (до 60 с, шаг 1 с). yamd стартует плагин раньше
  `mediad` (плагин T+16,2 с, `mediad` T+16,5…24 с), поэтому однократная
  проверка завершала супервизор и оставляла станцию без приёмника до ручного
  перезапуска. Ошибка `station-volume` теперь содержит stderr зависимости.
- Приёмка пилота 26.10.2026 (голос, кнопки, громкость, индикация) относится к
  пилотной сборке; бинарники этого изменения пересобраны и требуют отдельной
  живой приёмки. ARM64 controls, multiroom, холодная загрузка и длительный soak
  не проверены.

## 1.4.3

- Station Mini (`yandexmini`; BetterYAM also reports `YandexStationMini`): shared profile with the ARMhf receiver and the firmware ALSA from `/system/vendor/quasar/libs` preloaded. It plays on `softvol` (firmware `Master` -> dmix `dmixer`, 48 kHz S16_LE), so the station volume and the sender slider both apply. Alice stays up; clock and RGB are not used.
- `plug:` PCMs do not work in the receiver on the Mini: its alsa-lib loads a libsamplerate rate converter even for 48 kHz -> 48 kHz, and that module only resolves on Quasar's library path (`Unable to set hw parameters ... No such file or directory`).
- The Mini firmware has no D-Bus. The package now carries ARMhf `dbus-daemon`/`dbus-send` from the pinned dbus-1.16.2, run behind the packaged loader for profiles with `packagedDBus` only. Other models keep firmware D-Bus.
- BetterYAM binds only the LAN address and passes it as `YAM_API_URL`. The supervisor now accepts an address of one of its own interfaces as well as loopback; a remote token target is still rejected.
- The Mini's maind publishes `yandexmini-<mv_uuid>`; the id comes from the Linkplay factory file `/vendor/new_nvram_config`, not the boot serial (`nvramHostID`).

## 1.4.2

- Light 2 (`yandexplum`, `plum`) uses the Station 2 shared mixer `plug:dmix_spk` with the ARMhf receiver and firmware ALSA, so Alice stays up. Avahi reuses `YandexLite-gen2-<device id>`. YAM takes the segment clock and the 3 LEDs for the whole time the service runs and restores the clock frame on stop.

## 1.4.1

- Яндекс Станция Лайт (`yandexmicro`): shared-профиль по образцу Станции 2 — ARMhf receiver 5.6.2, общий `plug:dmix_spk` 48 кГц/S16_LE с прелоадом штатной ALSA, Алиса сохраняется, mDNS-хост `yandexmicro-<serial>`, иконка HomePod mini. Часы/RGB не управляются.

## 1.3.2

- One static ARMv7 supervisor for all supported kernels; remove duplicate AArch64 supervisor and obsolete AirPlay 1 receiver payloads.
- Share AArch64 libc/loader between Avahi and AirPlay; dynamically link namespace helper and stock OpenSSL; small FFmpeg/section-GC builds.
- Deduplicate copyright notices without changing unique texts. Ship runtime + notices; keep source/build/docs in Git. One universal YAM package/ID remains the default.

## 1.3.1

- Select HomePod for Station 2 and HomePod mini for Mini 3 Pro; preserve the original Light 2 HomePod mini identity. Keep Bonjour and `/info` consistent through per-profile receiver configuration.
- Document icon assignments and extension rules in CONTRIBUTE.md. Reconnect delay remains an open issue.

# Changelog

## 1.3.0

- Station 2 / Mini 3 Pro: настоящий AirPlay 2, Shairport Sync 5.6.2 и NQPTP 1.2.9/smi11.
- Штатные shared PCM, 48 кГц/S16_LE, Алиса сохраняется; приватные зависимости вместо замены системных.
- HomePod model advertisement, encrypted control/events, buffered AAC и PTP; модельные варианты стандартного .yap для экономии flash.
- Исходники и воспроизводимые инструкции для обеих ABI, проверка занятых timing-портов и владение четырьмя дочерними процессами.

## 1.2.0

- Единый YAM-плагин: точные профили Station 2 и Mini 3 Pro с проверенным AirPlay1, прямым shared ALSA и сохранением Алисы.
- AArch64 supervisor, ARMhf/AArch64 receivers; Plum AirPlay2 сохранён отдельно.
- Приватные D-Bus/Avahi namespace, штатный serial mDNS hostname без конфликта адресов, ограниченные RAM-логи.
- Обратимая миграция старого standalone автозапуска и общий Python packager.
- CONTRIBUTE.md для владельцев/ИИ-агентов; исходники, лицензии и provenance новых зависимостей.
## 1.2.0

- Профиль Яндекс Станции Миди: кольцо из 24 светодиодов, часы с цифрами 1..4, работа рядом с Алисой (звук через общий dmix, mDNS без конфликта с Quasar). См. `docs/MIDI.md`.
- Громкость станции через пакет `station-volume`: ползунок AirPlay выставляет громкость станции, изменения со станции показываются во время сессии.
- При работающей Алисе кольцо и часы отпускаются вне AirPlay-сессии.
- Профиль выбирается по модели из YAM; кольцо и часы Plum не изменились.

## 1.1.5

- Ускорено целевое обновление визуализатора до 20 FPS (50 мс).
- Сохранена центральная симметричная анимация и статическое имя `Я.Станция`.
- Базовый релиз для подготовки публичного репозитория; поддерживаемый профиль — Plum (Лайт 2).
