# TripGo — репозиторий для лабораторных работ

Учебный сервис поездок для курса «Разработка микросервисов на Go». Работы
с номером NN сдаются веткой `homework/NN` → PR в `main` своего форка
(подробности в [`grading.md`](https://github.com/course-go-autumn-2026/course/blob/main/homework/docs/grading.md)).

Что сделано к текущему моменту:

- **ЛР1** — три ручки (`createTrip`, `getTrip`, `finishTrip`), `/health` и
  `/ready`, миграции, pgxpool, squirrel, собственный менеджер транзакций.
- **ЛР2** — телеметрия: трейсы и метрики через OpenTelemetry, корреляция логов
  с трейсами, экспорт в коллектор.
- **ЛР3** — координаты поездок, маршрут, сканер устаревших поездок, ограниченная
  очередь и worker pool.
- **ЛР4** — gRPC-транспорт рядом с HTTP и gRPC-гейтвей в Push Service.

## Быстрый старт

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

Проверка:

```bash
curl -sS localhost:8080/health
curl -sS localhost:8080/ready

curl -sS -X POST localhost:8080/api/v1/trips \
  -H 'content-type: application/json' \
  -d '{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c",
       "driver_id":"8860b315-ec86-42eb-a17c-7c163d721ff5",
       "start_point":{"latitude":59.9398,"longitude":30.3146},
       "end_point":{"latitude":59.9290,"longitude":30.3626},
       "price":1450}'
```

## Архитектура: слои и зависимости

Зависимости идут строго внутрь: транспорт → usecase → domain, домен не
импортирует ничего из репозитория и инфраструктуры.

- **`cmd/trip-service`** (main) — composition root: читает конфиг из env,
  собирает контейнер, запуск, ожидание сигнала (SIGTERM/SIGINT), graceful
  shutdown.
- **`internal/container`** — единственное место, где «сходятся» все
  зависимости. Наружу отдаёт только собранный App и Shutdown.
- **`internal/server`** — сборка HTTP-сервера: chi, цепочка middleware,
  ChiServerOptions.
- **`internal/http`** — транспорт: хендлеры, маппинг ошибок в Problem
  (RFC 9457).
- **`internal/usecase`** — бизнес-логика; зависит только от собственных узких
  интерфейсов потребителя, а не от всего репозитория. Интерфейсы объявлены на
  стороне usecase, а не в репозитории.
- **`internal/repository`** — слой репозитория. Зависит только от собственных
  неэкспортируемых интерфейсов.
- **`internal/queries`** — SQL-слой: построение запросов через squirrel,
  маппинг pgx-ошибок в доменные ошибки.
- **`internal/domain/trip`** — доменные правила, статусы и переходы, ошибки
  домена. Не знает про БД, HTTP и телеметрию.
- **`internal/infra`** — postgres (пул, транзакции, otelpgx), telemetry
  (OTel SDK, логгер, метрики).
- **`api/generated`** — код, сгенерированный из OpenAPI-контракта. Не
  редактируется.

Поток вызовов:

```
Бизнес-логика ставит атомарные задачи
Репозиторий выбирает доступные инструменты
Queries      строит и выполняет SQL
Infra        даёт доступ к БД, кешам, брокерам и т.д.
```

Это позволяет заменять слои независимо: добавить кеш или сменить библиотеку/БД
— правится только `queries`, слой репозитория не трогается.

Порядок шатдауна — обратный порядку сборки: `httpServer.Shutdown(ctx)` →
`grpcServer.GracefulStop()` → остановка сканера → drain очереди воркерами →
закрытие Push-клиента и пула БД → `telemetry.Shutdown` (flush), всё под
`SHUTDOWN_TIMEOUT`. Если gRPC не успевает завершиться, вызывается `Stop()`.

## Опрос устаревших поездок

Пока поездка активна, устройство присылает координаты в `POST /api/v1/trips/{tripId}/positions`. Если координат давно нет, сервис сам
просит устройство прислать их через Push Service. Маршрут отдаёт `GET /api/v1/trips/{tripId}/positions`.

Схема фонового опроса:

```text
time.Ticker (POSITION_CHECK_INTERVAL)
        │
        ▼
Scanner ── ListStaleTrips(ctx, POSITION_STALE_AFTER) ── PostgreSQL
        │
        │ Enqueue без блокировки
        ▼
ограниченная очередь (POSITION_QUEUE_SIZE)
        │
        ▼
POSITION_WORKERS воркеров
        │
        ▼
internal/gateway/push ── SendPush (gRPC) ── Push Service
```

На каждом тике сканер одним SQL-запросом выбирает активные поездки, у которых `COALESCE(last_position_at, started_at)` старше `POSITION_STALE_AFTER`. Условие по времени считается в PostgreSQL, порядок — от самых давно молчащих. Тики не накладываются: сканер — одна горутина и выполняет обход синхронно.

Очередь дедуплицирует поездки: одна поездка не может находиться в ней дважды.
Если координата пришла, пока задача ждала в очереди, задача отменяется и в Push
Service не уходит. Воркеров фиксированное число, на задачу горутина не
создаётся, вызов Push Service ограничен `PUSH_REQUEST_TIMEOUT`.

При переполнении очереди задача не блокирует сканер:

- поездка не ставится в очередь;
- увеличивается `tripgo.stale_checks{result="dropped"}`;
- пишется лог уровня `Warn`;
- поездка не теряется — она останется в выборке на следующем тике.

Метрики:

| Метрика | Тип | Что показывает |
|---|---|---|
| `tripgo.positions.saved` | counter | сохранённые координаты |
| `tripgo.stale_checks{result}` | counter | `queued`, `duplicate`, `dropped` |
| `tripgo.position_requests.queue.size` | gauge | сколько задач ждёт в очереди |
| `tripgo.position_requests.workers.active` | gauge | сколько воркеров занято |
| `tripgo.position_requests{result}` | counter | `success`, `error`, `cancelled` |
| `tripgo.position_requests.duration{result}` | histogram | длительность вызова Push Service |

Исходящий вызов Push Service инструментирован трейсом и метрикой
`rpc.client.duration{rpc.method, rpc.grpc.status_code}`.

Параметры:

| Переменная | По умолчанию | Описание |
|---|---|---|
| `POSITION_CHECK_INTERVAL` | `30s` | период сканера и пауза между повторными пушами |
| `POSITION_STALE_AFTER` | `60s` | через сколько без координат поездка считается устаревшей |
| `POSITION_WORKERS` | `4` | число воркеров |
| `POSITION_QUEUE_SIZE` | `100` | ёмкость очереди |
| `PUSH_GRPC_ADDR` | из `.env` | gRPC-адрес Push Service |
| `PUSH_REQUEST_TIMEOUT` | `1s` | таймаут одной попытки запроса координаты |

## События о завершении поездки

После успешного завершения поездки (`Finish` закоммитил новый статус и запись
истории) сервис публикует `TripCompletedEvent` в `trip.events.v1`. Публикация
идёт синхронно из usecase через `internal/infra/kafka` (клиент брокера —
franz-go, пакет `kgo`):

| Параметр | Значение |
|---|---|
| Топик | `TRIP_EVENTS_TOPIC`, по умолчанию `trip.events.v1` |
| Ключ | `trip_id` |
| Заголовки | `event_type: trip.completed`, `event_id: <uuid>`, `content-type: application/json` |
| Тело | JSON по контракту [`contracts/events/README.md`](contracts/events/README.md) |

`event_id` генерируется один раз при формировании события; в поле и в заголовке
лежит одно и то же значение. Время в теле — RFC 3339 в UTC.

Ошибка публикации не откатывает поездку: клиент получает `200`, в лог пишется
запись уровня `Error`, а счётчик `tripgo.events.published{result="error"}`
растёт. **Событие при этом теряется.** Окно потери — между коммитом транзакции
в PostgreSQL и подтверждением записи брокером: если брокер недоступен, запись
не прошла, или процесс упал после коммита, но до публикации, событие не будет
доставлено повторно. Это известное ограничение; в ЛР5 его закрывает
transactional outbox (вариант A).

Метрики публикации:

| Метрика | Тип | Лейблы |
|---|---|---|
| `messaging.publish.duration` | histogram | `messaging.destination.name` |
| `tripgo.events.published` | counter | `event_type`, `result` = `ok` \| `error` |

Параметры:

| Переменная | По умолчанию | Описание |
|---|---|---|
| `BROKER_BROKERS` | из `.env` | список адресов брокеров через запятую |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` | топик событий о завершении поездки |
| `BROKER_PUBLISH_TIMEOUT` | `3s` | таймаут одной публикации |

Проверить сообщение можно так (адрес брокера печатает `tripgoctl connect`):

```bash
rpk topic consume trip.events.v1 --num 1 --brokers "$BROKER_BROKERS"
```

## Команды создания поездки

Сервис читает `trip.commands.v1` группой `trip-service`. Команды кладём руками
через Redpanda Console, отдельной утилиты нет.

| Параметр | Значение |
|---|---|
| Топик | `TRIP_COMMANDS_TOPIC`, по умолчанию `trip.commands.v1` |
| Ключ | `driver_id` — команды одного водителя попадают в одну партицию |
| Заголовки | `content-type: application/json` |
| DLQ | `TRIP_COMMANDS_DLQ_TOPIC`, по умолчанию `trip.commands.v1.dlq` |
| Consumer-группа | `CONSUMER_GROUP`, по умолчанию `trip-service` |
| Тело | JSON по контракту [`contracts/events/README.md`](contracts/events/README.md) |

Обработка:

- партиции читаются независимо и обрабатываются параллельно, внутри партиции
  сообщения идут строго по порядку;
- оффсет коммитится вручную только после успешной обработки; автокоммит
  выключен;
- идемпотентность: `command_id` вставляется в `processed_commands` в одной
  транзакции с созданием поездки. `ON CONFLICT (command_id) DO NOTHING`
  возвращает `false` для повтора — вторая поездка не создаётся, а результат
  учитывается как `tripgo.commands.consumed{result="duplicate"}`;
- битый JSON, невалидные поля и ошибка обработки отправляют сообщение в DLQ как
  есть, с заголовками `dlq.reason`, `dlq.error`, `dlq.original_topic`,
  `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`. Отправка
  в DLQ логируется уровнем `Error`, после успешной отправки оффсет коммитится,
  и партиция продолжает обрабатываться;
- ошибка обработки, включая временную ошибку БД, сразу отправляет команду
  в DLQ. При сбое публикации в DLQ или коммита брокер может доставить ту же
  запись повторно. Партиция продолжает с этой записи, сохраняя порядок.
  Если публикация уже прошла, повтор можно определить по исходным топику,
  партиции и оффсету в заголовках DLQ.

При остановке consumer прекращает чтение, даёт уже запущенной обработке
завершиться и коммитит её оффсеты перед закрытием клиента.

Метрики:

| Метрика | Тип | Лейблы |
|---|---|---|
| `tripgo.commands.consumed` | counter | `result` = `ok` \| `duplicate` \| `dlq` |
| `tripgo.consumer.lag` | gauge | — |

Проверить обработку:

```bash
rpk topic consume trip.commands.v1.dlq --num 1 --brokers "$BROKER_BROKERS"
rpk group describe trip-service --brokers "$BROKER_BROKERS"   # lag должен уходить в ноль
```

Первый сценарий: валидная команда создаёт поездку. Второй: та же команда с тем
же `command_id` не создаёт вторую. Третий: битое сообщение уезжает в DLQ и не
блокирует следующие.

Интеграционный тест consumer использует PostgreSQL и брокер из
`DATABASE_URL` и `BROKER_BROKERS`. После `tripgoctl connect` и `make migrate`
его можно запустить через `make test-integration`. Тест создаёт отдельные
топики, проверяет повтор команды в другой партиции, содержимое DLQ и коммит
оффсетов после временного сбоя публикации в DLQ.

## Переменные окружения

Полный список с значениями по умолчанию — в [`.env.example`](.env.example);
`.env` генерирует `tripgoctl environment start`.

| Переменная | Описание |
|---|---|
| `HTTP_ADDR` | адрес HTTP-сервера |
| `GRPC_ADDR` | адрес gRPC-сервера |
| `LOG_LEVEL` | уровень логирования (`debug`, `info`, `warn`, `error`) |
| `SHUTDOWN_TIMEOUT` | бюджет graceful shutdown |
| `HTTP_READ_TIMEOUT` | таймаут чтения запроса |
| `HTTP_READ_HEADER_TIMEOUT` | таймаут чтения заголовков |
| `HTTP_WRITE_TIMEOUT` | таймаут записи ответа |
| `HTTP_IDLE_TIMEOUT` | таймаут keep-alive соединений |
| `DATABASE_URL` | строка подключения к PostgreSQL |
| `DATABASE_MAX_CONNS` | максимум соединений в пуле |
| `DATABASE_MIN_CONNS` | минимум соединений в пуле |
| `DATABASE_MAX_CONN_LIFETIME` | время жизни соединения |
| `DATABASE_CONNECT_TIMEOUT` | таймаут подключения/ping |
| `DATABASE_QUERY_TIMEOUT` | таймаут каждого запроса к БД |
| `OTEL_SERVICE_NAME` | имя сервиса в телеметрии |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | адрес OTLP-коллектора |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | протокол экспорта (`http/protobuf`) |
| `OTEL_RESOURCE_ATTRIBUTES` | доп. атрибуты ресурса (`service.namespace`, `deployment.environment`) |
| `OTEL_TRACES_SAMPLER` | сэмплирование трейсов |
| `OTEL_TRACES_SAMPLER_ARG` | аргумент сэмплера |
| `TELEMETRY_FLUSH_TIMEOUT` | бюджет финального flush телеметрии при шатдауне |
| `POSITION_CHECK_INTERVAL` | период фонового сканера |
| `POSITION_STALE_AFTER` | порог устаревания координат |
| `POSITION_WORKERS` | число воркеров пула |
| `POSITION_QUEUE_SIZE` | ёмкость очереди задач |
| `PUSH_GRPC_ADDR` | gRPC-адрес Push Service |
| `PUSH_REQUEST_TIMEOUT` | таймаут запроса координаты |
| `BROKER_BROKERS` | адреса брокеров через запятую |
| `TRIP_EVENTS_TOPIC` | топик событий о завершении поездки |
| `TRIP_COMMANDS_TOPIC` | топик команд создания поездки |
| `TRIP_COMMANDS_DLQ_TOPIC` | топик необработанных команд |
| `CONSUMER_GROUP` | consumer-группа сервиса |
| `BROKER_PUBLISH_TIMEOUT` | таймаут публикации в брокер и коммита оффсета |

## Makefile

| Цель | Что делает |
|---|---|
| `make migrate` | накатывает миграции goose (`DATABASE_URL` берётся из `.env`) |
| `make run` | запускает сервис локально |
| `make generate` | генерирует код по OpenAPI, protobuf и моки |
| `make lint` | golangci-lint (правила слоёв по depguard) |
| `make test-unit` | юнит-тесты с `-race`, покрытие пакетов `internal/...` |
| `make test-integration` | интеграционные тесты на реальном PostgreSQL |
| `make test` | всё вместе + сводка покрытия |

## Docker

Многостадийная сборка — `deploy/Dockerfile`:

- в builder-стадии собирается статический бинарь (`CGO_ENABLED=0`);
- в итоговый образ на базе `gcr.io/distroless/static-debian12:nonroot` кладётся
  только бинарь.

```bash
docker build -t trip-service:lab1 -f deploy/Dockerfile .
```

Размер image 18.7MB.

Запуск рядом с PostgreSQL:

```bash
docker run --rm --network host --env-file .env trip-service:lab1
curl -sS localhost:8080/ready
```

## Решения и отступления

- Транзакции стартуют с `ReadCommitted` (меняется только кодом — если
  понадобится, вынесу в конфиг). Корректность обеспечивается ограничениями БД
  (индексы).
- В хендлерах линтер ругался, что error всегда nil, но убрать его нельзя: это
  часть сигнатуры `StrictServerInterface`; на int32 — конвертация в структуру,
  сгенерированную по контракту (`api.Problem.Status`).
