---
id: "0009"
title: "Evaly: стоимость artifact ID validation и JSON-копий evidence / saved views"
status: done
priority: medium
created: 2026-10-12
---

## Зачем

Снизить стоимость проверки идентификаторов и копирования JSON.

## Что сделать

Evaly: стоимость artifact ID validation и JSON-копий evidence / saved views. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены критерии исходного задания, включая проверки отказов и границы применимости.

## Заметки

Результат — [665479f](https://github.com/skosovsky/evaly/commit/665479f4807f4b26de738a2f550f9706f100f3e4). Источник — `.cursor/tasks/performance-memory-2026-10-12.md`.



### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# Evaly: стоимость artifact ID validation и JSON-копий evidence / saved views

Статус: выполнено и принято на candidate `665479f4807f4b26de738a2f550f9706f100f3e4`. Reviewer A: **25/25 PASS, полнота 100%, APPROVE**. Reviewer B: **APPROVE, 0 найденных неисправленных correctness findings**. Scope: только `evaly`; без изменений потребителей, toolsy, соседних библиотек и dependency pins.

Заключения и closing record: `evidence/performance-memory-2026-10-12/acceptance/summary.md`. Архив raw logs, профилей, benchstat и reproduce script: `.cursor/tasks/evidence/performance-memory-2026-10-12/published-docs-reviews/performance-memory-2026-10-12/` (исходный committed пакет остаётся в SHA приёмки). Все performance gates и обязательные CI/race/fuzz checks PASS. Ниже сохранена исходная постановка и baseline исследования.

## Цель задачи

Убрать компиляцию одного и того же regexp на каждой проверке artifact ID; снизить временные выделения памяти на capture/sealing и повторном чтении saved views, сохранив проверки целостности и изоляцию. Это задача на allocation pressure и CPU, **не утверждение об утечке памяти**.

## Подтверждённая исходная точка

Commit `ca98aafa445eb6ab82f1825941aa4b2cb82ee63d`, Go `1.27.1`, darwin/arm64, Apple M1 Max. Изолированная копия через `git archive HEAD`, `GOWORK=off`, общий lock для Go-команд, `-benchmem -benchtime=150ms -count=3`. Числа ниже — медианы трёх повторов, не p95 и не consumer throughput.

| Операция | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| validArtifactID, текущий regexp.MatchString | 57327 | 118609 | 1693 |
| Тот же regexp, compiled diagnostic | 234.5 | 0 | 0 |
| NewEnvelope("evidence", "experiment_123", {result:"ok"}) | 68662 | 125439 | 1838 |
| Capture: NewCapture + Record + Seal, payload text=128B | 27642 | 19465 | 290 |
| Capture: NewCapture + Record + Seal, payload text=16KiB | 468223 | 703229 | 330 |
| Record после заполнения MaxEvents, payload text=16KiB | 299377 | 502760 | 178 |
| cloneJSON(Event), payload text=16KiB | 38364 | 37304 | 6 |
| Диагностическая typed copy валидного Event, 16KiB | 2024 | 18448 | 2 |
| SavedView Restore, input/output по 16KiB | 1350231 | 2063389 | 755 |
| SavedView.View, input/output по 16KiB | 279148 | 453353 | 80 |
| Rescore с 8 trivial graders, input/output по 16KiB | 4076374 | 5835878 | 2201 |

1. `artifact.go:23-25`: `regexp.MatchString` каждый раз компилирует выражение с `{1,128}`. Этот helper вызывается из ValidateEnvelope и FileStore.Get; одна проверка сама выделяет ~116KiB. Диагностический вариант использует **то же** выражение; тест проверяет эквивалентность на пустом/коротком ID, 128/129 символах, slash, unicode, whitespace и NUL.
2. `evidence.go:213-237`: `Record` клонирует Event через JSON до policy и после validation, между ними canonicalization. `FieldPolicy.Project` отдельно canonicalizes и unmarshals payload. `MaxEvents` проверяется только после policy и канонизации; заполненный capture продолжает выделять ~491KiB на отклонённое событие 16KiB. Тест подтверждает, что retained events остаются равны 1, diagnostics ограничены, sealed record проходит ValidateEvidence. **Не менять порядок callbacks/errors незаметно:** дорогое отклонение подтверждено, но ранний return может изменить наблюдаемый контракт.
3. `rescore.go:114-140,254,280`: View клонирует весь record и декодирует свежие domain values; Rescore вызывает Record + RestoreSavedView до grader dispatch. Восемь graders закономерно требуют независимые views. Дополнительная стоимость повторной JSON-обработки подтверждена встроенным BenchmarkSavedViewValidation; это baseline для оптимизации, не доказательство, что все проверки избыточны.

Evidence: `ai-libs/reviews/library-performance-2026-10-12/evaly/` — `performance_audit_test.go`, `bench.log`, `envelope.log`, `race.log`, `report.md`. Путь относительно общего каталога проектов: `../ai-libs/reviews/library-performance-2026-10-12/evaly/`.

## Реализация

- В первую очередь использовать один compiled regexp или эквивалентную ASCII-проверку ID. Язык допустимых ID должен остаться идентичным.
- Для принадлежащих библиотеке record/Event типов оценить специализированные копии вместо JSON round-trip; отдельно сохранить validation/normalization, которые раньше давала сериализация. Не применять diagnostic typed copy к произвольному BYOT значению.
- Убрать повторные decode/canonicalization на доказанно доверенных внутренних границах, сохранив полную проверку внешнего restore, canonical bytes, numeric lexemes и checksum/revision.
- Для saturated capture сначала закрепить тестами order/number of policy callbacks и precedence ошибок, затем оптимизировать работу без изменения этих контрактов. Если нужен новый контракт для раннего отказа — вынести решение отдельно, не считать молчаливый skip policy исправлением.
- Для SavedView сохранять свежие значения для каждого grader; не переиспользовать mutable View. Callback codecs остаются host-owned и должны получать согласованный объём проверок.

## Инварианты и обязательные проверки

1. Никаких изменений публичных сигнатур, wire schema, revision/checksum semantics, duplicate-key/UTF-8/trailing JSON/number checks.
2. Caller input не изменяется policy; policy output и returned records не меняют private state; graders изолированы друг от друга. Проверять nested maps/slices/raw bytes, nil/empty distinctions и invalid payloads.
3. Privacy projection выполняется до retention; immutable snapshots не удерживают raw запрещённые данные. MaxEvents/MaxBytes и diagnostic caps сохраняются.
4. Scheduler: bounded concurrency, SerialShared, cleanup, cancellation, budget и retained cancelled slots не меняются. В исследовании targeted race прошёл для соответствующих existing tests; это не полный race аудит всех модулей.
5. Все новые tests в AAA. Перенести воспроизводящие benchmarks в библиотеку; profiler нужен для выбранных дальнейших JSON-изменений. Не оценивать производительность по race-build.

## Измеримые критерии

- ID validation после прогрева: **0 allocs/op, 0 B/op** для допустимого ID и representative invalid IDs; идентичные решения old/new на boundary corpus + fuzz. Диагностический baseline подтверждает достижимость.
- Для capture FreshRecordAndSeal и SaturatedRecord на payload text=16KiB: снизить медиану B/op **не менее чем на 20%** относительно baseline, повторённого на том же runner/toolchain; ns/op не хуже baseline более чем на 10%. Это **целевой gate реализации**, не уже достигнутый результат.
- Для SavedView.View 16KiB: снизить B/op не менее чем на 20%; Rescore_8 не регрессирует по медианам B/op, allocs/op, ns/op более чем на 10%. Та же оговорка: gate задан для будущей реализации.
- Повторить всю benchmark matrix, минимум 5 samples baseline/candidate, одинаковые Go/CPU/GOMAXPROCS/fixtures, без параллельных сборок. Сохранить raw logs, benchstat, commit candidate; при недостижении gates задача не закрыта.
- `go test ./...` и `go test -race ./...` root-module; contracttest и затронутые nested modules по репозиторному CI. Никаких пропущенных correctness failures ради performance.

## Приёмка двумя независимыми субагентами

Оба проверяют **один и тот же финальный candidate SHA**, независимо читают diff, tests и raw results.

- **A — полнота:** matrix каждого требования → реализация → тест/benchmark → evidence. Процент считается по обязательным пунктам; приёмка только **100%**, никаких неподтверждённых галочек. Любой deferred performance gate означает неполную задачу.
- **B — отсутствие ошибок:** adversarial review cloning, callback/error ordering, privacy, cancellation, concurrency и revision integrity. Требуется **0 найденных неисправленных correctness findings**; фраза не означает математическое доказательство отсутствия ошибок.

После исправлений findings оба reviewer повторно проверяют финальный SHA. Без двух заключений задача остаётся открытой.


## Локальный пакет доказательств и правила завершения

Самодостаточный пакет исходного аудита расположен рядом с задачей: `.cursor/tasks/evidence/performance-memory-2026-10-12/` от корня этой библиотеки. Он содержит probes, raw logs и описание исследования; упоминания `ai-libs` и `/tmp` выше обозначают исходное место аудита, а не обязательные зависимости будущих проверок. Репозиторий библиотеки является единственным scope реализации.

Для воспроизведения создать изолированный checkout указанного baseline SHA, перенести probe-файлы в пакеты, указанные в report/README, и выполнить сохранённые команды с `GOWORK=off` и writable `GOCACHE`. Сохранённый `audit-run.py` сериализует Go-процессы, если воспроизводятся несколько аудитов: вызвать `python3 <путь-к-evidence>/audit-run.py go test ...` из нужного пакета/модуля. Установки cache/lock сами по себе не влияют на контракты библиотеки. Benchmark запускать отдельно от компиляции/race/другой тяжёлой нагрузки. Если baseline требует свою Go toolchain, сохранить её для candidate comparison.

Исходные characterization tests намеренно фиксируют старую неэффективность/retention. Их PASS подтверждает finding, а не завершение задачи; после исправления создать regression assertions на целевой контракт, не сохранять ожидание старого дефекта. Перенести постоянные regression tests/benchmarks в обычные test packages библиотеки. Не переносить затраты measured invocation в fixture setup ради gate.

Для окончательной приёмки заранее зафиксировать атомарный список обязательных требований. Reviewer A считает `100 × PASS / total`; FAIL, NOT RUN и частичные результаты не засчитываются. Reviewer B независимо ищет correctness/concurrency/compatibility ошибки и контрпримеры. DONE требует 100%/APPROVE A, APPROVE B без найденных неисправленных ошибок, все обязательные gates/checks PASS на одном final commit/tree. Новые изменения после verdict требуют повторной проверки затронутых требований обоими. Не менять знаменатель/пороги задним числом ради приёмки. Указать ограничения проверки: отсутствие найденных ошибок не является абсолютной гарантией.

Эта постановка не разрешает публикацию релиза, обновление consumer pins, изменения соседних библиотек или ослабление защит ради производительности. Текущий результат — исследование и задача; production-исправление ещё не выполнено.

## Goal

```text
Выполни .cursor/tasks/performance-memory-2026-10-12.md. Доведи до приёмки двумя независимыми субагентами: полнота 100%, отсутствие найденных неисправленных ошибок.
```
~~~~~~~~
