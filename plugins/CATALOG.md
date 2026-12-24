# Каталог плагинов Crit Team

Выбери задачу и выполни нужную команду в терминале. Нужен Python 3.9 или новее. Плагины работают с твоими правами. Проверь код и замени учебные пути, адреса и номера своими.

```sh
crit-team plugins list
crit-team plugins status
```

## Профили

При первой установке включены inbox, reactions, guided-review, incremental-review, review-history и agent-workflow. В минимальном профиле можно читать diff, комментировать и завершать ревью. Верни configured, чтобы восстановить свой выбор. После переключения перезапусти Inbox и открой новый раунд.

```sh
crit-team plugins profile minimal
```

```sh
crit-team plugins profile configured
```

## Главы и повторное ревью

**guided-review** собирает обзор и главы по видимым изменениям. Уже сохранённый обзор останется прежним.

```sh
crit-team plugins enable guided-review
```

**incremental-review** открывает изменения с прошлого ревью. В повторном обзоре у каждого открытого замечания своя глава. Для сравнения из терминала используй `crit-team open --since OLD_HEAD main HEAD` с точным предыдущим коммитом.

```sh
crit-team plugins enable incremental-review
```

**review-history** переносит обсуждения и ответы между раундами. Если строка исчезла, обсуждение останется в истории. Отключи этот плагин, чтобы оценивать изменения с чистого листа.

```sh
crit-team plugins enable review-history
```

**review-shortcuts** переключает главы стрелками влево и вправо, а блоки изменений стрелками вверх и вниз. Пробел отмечает главу прочитанной. Shift + пробел отмечает её и открывает первую непрочитанную.

```sh
crit-team plugins enable review-shortcuts
```

## Очередь и время

**review-followup** выделяет новые версии и ответы на замечания в назначенных и отслеживаемых PR и MR. Для сравнения учитываются последние 20 локальных результатов. Обнови плагин источника, чтобы получать сведения об ответах.

```sh
crit-team plugins enable review-followup
```

**review-estimator** оценивает длительность ревью по размеру изменений и накопленному времени работы.

```sh
crit-team plugins enable review-estimator
```

**review-priority** поднимает в очереди блокирующие изменения, ответы и давно ожидающие ревью. Ручные приоритеты и закреплённые карточки сохраняются.

```sh
crit-team plugins enable review-priority
```

**review-analytics** считает время активной работы и решения локально. Таймер останавливается после минуты бездействия, при потере фокуса и после Finish. Посмотри сводку командой `crit-team analytics`.

```sh
crit-team plugins enable review-analytics
```

**review-preloader** заранее готовит назначенные ревью, пока работает Inbox. Готовый обзор можно использовать повторно в течение 30 минут. При включённом ai-review провайдер автоматически получит diff до открытия карточки.

```sh
crit-team plugins enable review-preloader
```

## Агенты, скриншоты и отправка

**agent-workflow** сохраняет ключ раунда для агента. Запусти `crit-team workflow start --session ID` с ID из `crit-team team list`. Сохрани ключ из ответа. Команды `crit-team workflow pause KEY` и `crit-team workflow resume KEY` приостанавливают и возобновляют ожидание. Само ревью остаётся открытым. После перезапуска агента используй `crit-team workflow wait KEY --wait 45s`. Продолжать можно только при статусе finished с результатом нужной версии.

```sh
crit-team plugins enable agent-workflow
```

**ai-review** получает черновики замечаний от выбранной тобой программы. Она увидит diff, заголовок и сообщения коммитов. Проверь, куда программа передаёт данные. Если включён review-preloader, обработка назначенных ревью начинается в фоне.

```sh
crit-team plugins enable ai-review /absolute/path/to/reviewer
```

**visual-diff** запрашивает у твоей программы скриншоты до и после изменения по версиям кода и фрагментам главы. Программу для получения снимков нужно подключить отдельно.

```sh
crit-team plugins enable visual-diff /absolute/path/to/screenshot-provider
```

**review-delivery** добавляет Publish review для полного diff одного PR или MR из Inbox. Проверь адресата, аккаунт, версию и текст на экране Preview. Только Confirm and send отправляет решение. Finish сохраняет локальный результат. Для GitLab замечания объединяются в общее сообщение.

```sh
crit-team plugins enable review-delivery
```

## Inbox и уведомления

**inbox** показывает очередь и решения. Включён по умолчанию. Эта команда закрепит версию из текущей сборки и задаст обновление каждые 30 секунд.

```sh
crit-team plugins enable inbox --refresh 30
```

**sound** подаёт сигнал о новом ревью. Здесь громкость 30 из 100. Вместо `ready` можно выбрать `finished` для завершённых раундов или `all` для обоих событий.

```sh
crit-team plugins enable sound 30 ready
```

**reactions** добавляет эмодзи к обсуждениям и просьбы агенту прямо у кода. Включён по умолчанию. Для собственных подписей есть параметр `--labels`.

```sh
crit-team plugins enable reactions
```

## Что попадает в очередь

**github** добавляет назначенные тебе PR. Авторизуйся в `gh`. Укажи владельца, репозиторий и путь к его локальной копии.

```sh
crit-team plugins enable github demo/library "$HOME/code/library"
```

**gitlab** добавляет назначенные MR и обсуждения. Авторизуйся в `glab` на нужном сервере. Подставь имя сервера, числовой ID проекта и путь к клону.

```sh
crit-team plugins enable gitlab gitlab.example.org 42 "$HOME/code/library"
```

Для одного PR или MR добавь к соответствующей команде `--watch 17`, заменив 17 нужным номером. Перезапусти Inbox после изменения источников.

**documents** добавляет локальные документы из выбранной папки. Положи в неё Markdown-файл.

```sh
mkdir -p "$HOME/Review"
crit-team plugins enable documents "$HOME/Review"
```

## Главы и решения

**file-guide** создаёт главу для каждого изменённого файла. Открой новый диапазон коммитов, чтобы увидеть результат. Сохранённые главы останутся прежними.

```sh
crit-team plugins enable file-guide
```

**finish-board** ведёт локальный журнал решений по завершённым ревью.

```sh
crit-team plugins enable finish-board
```

## Как обновить или выключить плагин

Повтори `enable` с нужными параметрами. Для версии из проверенной папки `./plugins` добавь `--local`. Изменения попадут в профиль без пересборки. Перезапусти Inbox и открой новое ревью. Чтобы выключить плагин, укажи его имя, например для звука выполни следующую команду.

```sh
crit-team plugins disable sound
```

Навык для агента устанавливается отдельно через `crit-team setup codex` или `crit-team setup claude`.

[Как создать и проверить свой плагин](AUTHORING.md)
