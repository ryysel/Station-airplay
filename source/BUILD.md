# Сборка и упаковка

Обычная сборка заменяет Go-супервизор и упаковывает его с готовыми приёмниками из репозитория. Полная пересборка Shairport Sync и библиотек — отдельная процедура с кросс-компиляторами и подготовленными зависимостями.

Makefile нет. Команды ниже запускаются из корня клона, если явно не указан `cd source`.

## Инструменты и ОС

| Инструмент или среда | Когда нужен | Почему |
|---|---|---|
| Go **1.23+** | Сборка и проверки супервизора | Версия указана в `go.mod`; Go скачивает зависимости из `go.sum`. |
| Linux или WSL | Выполнение Go-тестов и целевой runtime | Код использует Linux-механизмы процессов, `/proc`, ALSA и D-Bus. Обычный `go test` на macOS не собирается из-за `Pdeathsig`. |
| Python **3.8+** | `scripts/package.py` | Создаёт архив `.yap` с фиксированными метаданными. Python 3.11+ нужен для `tests/test_package.py`, который импортирует `tomllib`. |
| UPX **5.2.1** | Компактный релизный пакет | Сжимает Go-супервизор и runtime-бинарники при упаковке; на колонке декомпрессор не нужен. |
| GCC/G++ и `make` | Полная сборка C/C++-компонентов | Shairport Sync, NQPTP, D-Bus и библиотеки написаны не на Go. Нужны ARMhf/AArch64 toolchain и совместимые заголовки. |
| CMake, autoconf, automake, libtool, pkg-config, patch | Полная сборка runtime | Настраивают зависимости, применяют патчи и находят библиотеки в целевой среде. |

На macOS можно кросс-компилировать Go-бинарник для Linux; для выполнения тестов используйте Linux/WSL или Linux-контейнер. Python-упаковщик работает также на macOS и Windows, но упаковывает Linux-бинарники — он не создаёт настольное приложение.

## 1. Получить исходники

```sh
git clone https://github.com/ryysel/Station-airplay.git
cd Station-airplay
```

Клон содержит `bin/` и `lib/` с уже собранным runtime. Если меняете только Go-код, их пересборка не нужна.

## 2. Проверить Go-код на Linux

```sh
cd source
go test ./...
go vet ./...
```

Тесты проверяют выбор профиля, конфигурацию, управление и обращения к API. `go vet` ищет ошибки, которые может обнаружить статический анализ. Ни одна из этих команд не подтверждает звук на станции.

Для изменений управления CI дополнительно выполняет:

```sh
go test -race -count=1 ./...
```

## 3. Собрать супервизор

Из `source/`:

```sh
supervisor=$(mktemp)
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 \
  go build -buildvcs=false -trimpath -ldflags='-s -w' \
  -o "$supervisor" .
install -m 755 "$supervisor" ../bin/station-airplay
rm -f "$supervisor"
cd ..
```

UPX сохраняет Go build ID. Если собирать прямо поверх совпадающего упакованного файла, Go может оставить его без изменений. Поэтому сначала создаём новый ELF во временном файле.

Получится один статический ARMv7-бинарник `bin/station-airplay`. `CGO_ENABLED=0` убирает зависимость самого супервизора от C-runtime; Shairport Sync и остальные дочерние программы всё ещё используют свои библиотеки. `-trimpath` убирает пути сборочной машины, `-s -w` — отладочные таблицы, `-buildvcs=false` — встраивание сведений VCS.

В CI также проверяется AArch64-цель супервизора:

```sh
(cd source && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 \
  go build -buildvcs=false -trimpath -ldflags='-s -w' \
  -o /tmp/station-airplay-aarch64 .)
```

Этот проверочный бинарник не заменяет ARMv7-файл в пакете. ABI приёмника выбирается отдельно по аудиобиблиотекам прошивки: AArch64-ядро не означает AArch64 userspace.

## 4. Сжать и упаковать `.yap`

Для релизной сборки используйте UPX 5.2.1, как в CI:

```sh
upx --best --lzma bin/station-airplay
upx -t bin/station-airplay
python3 scripts/package.py
```

CI сжимает супервизор. Runtime-бинарники (`shairport-sync-ap2`,
`dbus-daemon`, `dbus-send`, `avahi-daemon`, `nqptp`) сжимаются только в
распространяемом архиве флагом `--slim-runtime`; исходные файлы в `bin/`
остаются как собраны. `upx -t` проверяет целостность каждого файла, версия
UPX записывается в provenance. После смены упаковщика обязательны запуск под
qemu с sysroot колонки и живой сеанс: UPX меняет загрузку ELF, а не только
размер.

Упаковщик берёт `plugin.toml`, `bin/`, `lib/`, `config/`, `LICENSES/` и `third_party/licenses/`. Версия берётся из `plugin.toml`; для 2.0.9 результат — `dist/station-airplay-2.0.9.yap`. Скрипт печатает путь и SHA256. Исходники, документация и исходные архивы сторонних компонентов в пакет не входят.

`python3 scripts/package.py --slim-runtime` создаёт релизный архив; без флага runtime остаётся несжатым. Для проверки пакета с Python 3.11+:

```sh
python3 tests/test_package.py
```

Проверка создаёт пакет заново и проверяет манифест, состав, ELF-архитектуры, права выполнения и суммарный распакованный размер **менее 14 МиБ**. Полные команды CI: [ci.yml](../.github/workflows/ci.yml).

## `.yap` и `.yampkg` — разные результаты

Упаковщик этого репозитория создаёт универсальный legacy `.yap` с ID `station-airplay`. Модельные `.yampkg` релиза 2.0.9 содержат манифест YAM v2, launcher Luna, начальный JSON и `postinstall`. Их ID в Luna — `airplay.airplay-luna`.

`scripts/package_yampkg.py` пересобирает модельные `.yampkg` из опубликованного базового релиза: заменяет супервизор, launcher и начальный JSON, добавляет AArch64-приёмник и `libplist` для `pickle`, обновляет target, версию, `depends` и хеши манифеста. Матрица целей и канонический launcher лежат в [`release/yampkg`](../release/yampkg/README.md). `go build` и `scripts/package.py` по-прежнему создают только legacy `.yap`; для установки готового пакета v2 используйте [Releases](https://github.com/ryysel/Station-airplay/releases) или реестр по [инструкции](../docs/INSTALLATION.md).

С 2.1.8 публикуется один пакет на три плагина. Его собирает `scripts/build-release-bundle.py` из пакетов приёмника (`package_yampkg.py`) и helper (`yam-publish pack`): `--base-packages <каталог> --out <каталог> --luna-min 0.2.29`. Сборщик переписывает версии дескрипторов и манифест, встраивает панель и `postinstall`, затем читает каждый архив обратно и сверяет хэши.

## Полная сборка базового runtime

Базовый путь использует GCC/G++ 13 и каталог `AP2_BUILD_ROOT` с отдельными `armhf/sysroot` и `arm64/sysroot`. Sysroot — копия целевых заголовков и библиотек, с которыми кросс-компилятор связывает программу для станции. Пакеты и версии зафиксированы в [airplay2-build.json](../third_party/airplay2-build.json).

До запуска подготовьте sysroot и приватные входные файлы `stock-libasound.so.2`, `stock-libdbus-1.so.3` в каталогах обеих ABI; для AArch64 нужны также `stock-libcrypto.so.3` и `stock-libssl.so.3`. Они берутся из соответствующей прошивки для связывания. Их нельзя добавлять в распространяемый пакет. Для D-Bus также нужны заголовки `libexpat1-dev` на сборочной машине.

С уже подготовленным каталогом:

```sh
export AP2_BUILD_ROOT=/absolute/path/to/prepared-build
scripts/build-runtime.sh
scripts/build-airplay2.sh armhf
scripts/build-airplay2.sh arm64
```

`build-runtime.sh` обновляет D-Bus 1.16.2, статическую криптографию Mbed TLS 3.6.7 и namespace-helper. `build-airplay2.sh` собирает FFmpeg 7.1.3, Shairport Sync 5.6.2 и NQPTP 1.2.9. Результаты приёмника и NQPTP находятся в `$AP2_BUILD_ROOT/<abi>/output/`; перед упаковкой нужные файлы переносятся в `bin/` и проверяются с библиотеками из `lib/`.

Один ARMhf NQPTP обслуживает оба аудио-ABI. AArch64-приёмник использует штатные libc/ALSA/D-Bus/OpenSSL и пакетную libplist. ARMhf-приёмник собран под glibc прошивки (символы ≤2.29), получает пакетные библиотеки через `LD_LIBRARY_PATH` и предзагружает штатную ALSA для общего микшера. Отдельный загрузчик и вторая libc в пакет не входят. [Таблица профилей](../docs/SHARED_MODELS.md).

Базовый `build-airplay2.sh` отключает D-Bus-интерфейс Shairport Sync. Если заменить им control-enabled ARMhf-приёмник, звук может работать, но shared-управление будет потеряно. Для него нужен следующий путь.

## Сборка приёмника с shared-управлением

Используйте одноразовый Debian bullseye-контейнер. Смонтируйте репозиторий в `/repo`, а пустой постоянный сборочный каталог — в `/work`. Скрипты подготовки намеренно проверяют `/.dockerenv` и устанавливают пакеты внутри контейнера.

Внутри подготовленного контейнера, из `/repo`:

```sh
sh scripts/prepare-build.sh
sh scripts/prepare-armhf-deps.sh
bash scripts/build-controls-runtime.sh armhf
```

Первые две команды требуют доступа к пакетным репозиториям: они ставят cross-toolchain и извлекают закреплённые libgcrypt/libgpg-error. Третья использует локальные исходные архивы и применяет патчи из `support/`: модель объявления, Mbed TLS, команды D-Bus, обнаружение DACP по IPv4 и обратный канал AirPlay 2 до начала музыки.

Результат — `/work/armhf/shairport-sync`, рядом находятся логи сборки и отчёты `elf-dynamic.txt` / `elf-versions.txt`. Версии, ссылки на исходники Debian и контрольные суммы этой сборки: [controls-armhf.json](../third_party/controls-armhf.json). Перед заменой `bin/shairport-sync-ap2` проверьте разрешение всех динамических библиотек именно пакетным загрузчиком.

После `preplay-event-channel.patch` применяется `dbus-main-loop.patch`. При смене патчей начинайте с пустого `/work/armhf` и подготовьте зависимости заново. Для перелинковки с изменённой библиотекой установите её ARMhf dev-пакет в сборочном контейнере либо замените его в `deps` (для libgcrypt и libgpg-error), затем заново вызовите `bash scripts/build-controls-runtime.sh armhf`. Исходники Shairport Sync 5.6.3, FFmpeg и Mbed TLS находятся в `third_party/`; флаги, выбор библиотек и компиляция заглушки libmount заданы в самом скрипте.

В тестовой сборке для Станции 2 используется ARMhf: скопируйте `/work/armhf/shairport-sync` в `bin/shairport-sync-ap2` до упаковки. Для `pickle` сохраните `bin/shairport-sync-ap2-aarch64` 5.6.2 OpenSSL: сборка с D-Bus требует дополнительных библиотек. Для проверки меню используйте `python3 panel/make-page.py` и `scripts/package_yampkg.py` с базовым пакетом 2.1.22, содержащим панель. В legacy `.yap` панель не входит.

Опубликованный рецепт ранее выполнялся с кешированным сборочным образом. Пересборка из чистого образа, полное закрепление исходников зависимостей и комплект материалов для перелинковки остаются отдельными проверками публикации. AArch64 shared-управление не квалифицировано.

## Проверка после замены runtime

Проверьте `readelf -d/-V`, зависимости загрузчика, лицензии и контрольные суммы. Затем проверьте на целевой колонке обнаружение, сопряжение, звук, Алису, громкость, остановку всех дочерних процессов и повторное подключение. Мультирум проверяйте отдельно на двух колонках.

[Чек-лист на устройстве](../docs/CHECK_ON_YOUR_SPEAKER.md) и [происхождение компонентов](../third_party/README.md) задают границы результата. Успешная компиляция и ответ RTSP не подтверждают слышимый звук или точность синхронизации.

## Mini 3: зависимость управления от Luna

Сборка супервизора не меняется: пакет `bergamot` использует ARMhf receiver
и общий PCM `speakers`. Luna 0.2.25 выбирает нативный backend громкости Mini 3
по точной плате `yandex,bergamot`, а не по строке прошивки. Если сборка не
подтверждает запись, Luna откатывается в ALSA; проверена только прошивка
`0.369.1.50.4794652521.20261021.117`. Версии и результаты см. в
[отчёте](../docs/validation/MINI3_20261107.md). Это изменение не добавляет
новые бинарники runtime и не квалифицирует AArch64 controls Mini 3 Pro.
