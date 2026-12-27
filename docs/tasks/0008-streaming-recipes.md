---
id: "0008"
title: "Завершённое исполнение, достоверный capture и экспорт оценок"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Отличать завершение потока от успешного получения дескриптора.

## Что сделать

Завершённое исполнение, достоверный capture и экспорт оценок. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены критерии исходного задания, включая проверки отказов и границы применимости.

## Заметки

Результат — [fe0959b](https://github.com/skosovsky/evaly/commit/fe0959b7cd8e6dcd08aad399c1f33d56e6a4352b). Источник — `.cursor/docs/task1.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.


### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# Завершённое исполнение, достоверный capture и экспорт оценок

Issue: https://github.com/skosovsky/evaly/issues/1

## Цель и архитектурное решение

Обеспечить проверяемую композицию dataset → target → grading → сохранение/загрузка artifacts → export для потокового исполнения и частичных отказов. Успешный возврат handle, неполная телеметрия и отсутствие данных о расходе не должны превращаться в завершённое исполнение, положительную оценку или нулевую стоимость.

Основная задача — optional adapters, исполняемые recipes и consumer contract tests. Отсутствие автоматического преобразования внешних типов само по себе не является дефектом core. Core менять только при воспроизводимом нарушении универсального контракта, которое невозможно корректно выразить существующими ports. Обратная совместимость не требуется: при необходимом изменении удалить устаревшие ветки и обновить consumers, документацию и схемы без compatibility shims.

## Что уже есть и что необходимо добавить

- `runner.go`, `trial_execution.go`: typed `Target`, `TargetResult`, lifecycle и сохранение target usage при ошибке. Завершённость внешнего потока сейчас обязан обеспечить adapter; возврат без ошибки сам по себе переводит trial в `Completed`.
- `grader.go`: trusted `Instructions` отделены от projected `Data`; ошибка grader сохраняет usage и не является отрицательным quality score. Использовать этот контракт, а не создавать вторую систему grading.
- `evidence.go`: sequence/correlation, coverage, gaps, truncation, `MarkIncomplete` и проекция до retention. Нужен adapter, честно передающий полноту источника и terminal metadata.
- `budget.go`, `docs/budget.md`: `Usage.Known`, reservation/claim/reconcile и сохранение liability при unknown уже определены. Необходим явный host mapping внешних единиц для target и judge.
- `export.go`: доставка artifact, стабильная observation identity, классификация ошибок и reference dedup уже есть. Не хватает проверенного преобразования отдельных оценок в записи внешнего sink и интеграционного доказательства фактической доставки.
- `examples/integration`, `internal/fixtures`, `conformance`, `contracttest`: есть локальные workflow и schema fixtures. Дополнить их потоковыми и consumer сценариями, не дублируя всю инфраструктуру.

## Границы ответственности

1. Сохранить Bring Your Own Types: input/output/reference/environment принадлежат host; никакой обязательной общей модели сообщений, агентов или workflow.
2. Core не получает внешних runtime dependencies, сетевых клиентов, ключей, встроенных retries, outbox, тарифов или provider-specific statuses. Optional код с внешними зависимостями размещать в отдельном Go module; core его не импортирует.
3. Host владеет trusted instructions, unit conversion, privacy/retention, credentials, durable dedup, retries/reconciliation и production storage. Библиотека валидирует объявленные гарантии и явно отклоняет неподдерживаемые mappings.
4. Ограничить реализацию завершением stream внутри target adapter. Lazy/deferred handle без завершения отклоняется как unsupported; новый универсальный deferred scheduler в scope не входит.
5. Проверять реальную границу external SDK через optional consumer module. Детерминированный transport допустим, подмена всей интеграции проверкой DTO недостаточна. Live provider credentials не нужны для обязательной приёмки.

## Реализация: сначала контракт

Сначала дополнить `docs/integration-contract.md`, `docs/evidence-contract.md`, `docs/budget.md` и migration guidance: ownership, таблица terminal состояний, ошибки, accounting, export identity, поддерживаемые/неподдерживаемые mappings. Зафиксировать выбранный API adapters и semantic fixtures до реализации. При изменении сохраняемых данных синхронизировать schema generator, schemas, validators, restore и roundtrip tests. Идентичности adapters, policies и conversion должны быть зафиксированы в provenance и участвовать в воспроизводимости; конкретные номера форматов этим ТЗ не задаются.

### Target и judge

- Реализовать типизированные recipes/adapters поверх существующих ports. Не смешивать техническое завершение, фактический domain outcome и quality judgment; outcome подтверждается host-owned state/evidence, а не текстом ответа.
- Потребить stream до terminal состояния и закрыть на success, error, cancellation и decode failure. Получить terminal metadata до возврата `TargetResult`; определить приоритет ошибок чтения, закрытия и отмены. Не оставлять detached работу после возврата.
- Сохранить полученные evidence и billed usage при result+error, отмене и неполном потоке. Неизвестный terminal usage остаётся unknown; неполное исполнение не получает success. Ошибка закрытия не должна стирать уже полученный receipt.
- Для judge передавать trusted rubric отдельно от недоверенных projected данных. Сохранять usage при judge error, различать unavailable, insufficient evidence, отрицательную оценку и инфраструктурную ошибку. Включить adversarial данные, пытающиеся изменить rubric.

### Usage и capture

- Задать явную conversion policy с устойчивой identity, исходными и целевыми единицами, правилами округления и upper bound. Одно согласованное преобразование применяется к reservation, target и judge; Units автоматически не означают tokens или деньги.
- Unknown не превращается в known zero; total-only receipt не разбивается на input/output без источника данных. Если total достаточно для объявленной conversion, использовать его напрямую; иначе расход остаётся unknown. Некорректные/несовместимые единицы, отрицательные и нечисловые значения отклоняются без автоматического освобождения liability.
- Capture adapter задаёт последовательность и correlation в пределах trial, передаёт gaps/truncation и явно помечает неполный источник. Sampled telemetry не доказывает полный action log даже при непрерывной локальной нумерации.
- Потеря/ошибка required capture не улучшает score и не позволяет absence assertion пройти. Сохранить разрешённые события до отказа.
- Retention projection выполняется до записи в artifacts; отдельная export projection — до передачи sink. Проверить nested payloads, references и error diagnostics. Privacy sink не заменяет artifact privacy.

### Export и consumer CI

- Проецировать каждую assertion и metric отдельно, сохраняя grader identity, статус, metric unit/scale/direction и доступность результата. Не сводить grader error/unavailable к `false` или числовому нулю.
- Определить детерминированную identity записи из artifact identity, trial, grader, вида/имени результата и identity export projection. Повтор одной доставки сохраняет IDs; новые результаты не сталкиваются с прежними. Одинаковый ID с другим содержимым — conflict.
- Host orchestrates retries и dedup: проверить сбой после частичной доставки и повтор, включая неопределённый ответ после принятия записи sink. Не обещать exactly-once без host guarantees; delivery failure не меняет artifact verdict.
- Добавить переносимый optional consumer module и fixtures настоящего SDK target/judge и sink, упомянутых в issue. Проверить реальное создание и завершение evaluation span/записи через SDK с тестовым transport, включая отдельные assertions/metrics; одной проверки структуры DTO недостаточно.
- CI выполняет semantic fixtures с `-race -count=1` для двух наборов зависимостей: текущие исходники и закреплённые опубликованные dependencies. Опубликованный набор запускать с `GOWORK=off`, без локальных replacements. Для source-набора использовать воспроизводимый checkout и относительные пути; никаких абсолютных путей рабочего компьютера или неопубликованных материалов аудита.
- Фиксировать фактически проверенные dependency identities в отчёте CI. Если опубликованный API не поддерживает новую возможность, проверять явный unsupported outcome и документировать ограничение; не выдавать пропуск за успешную проверку полного сценария.
- Подключить optional module к проверкам осознанно: `Makefile` автоматически находит Go modules. Default core validation должна оставаться воспроизводимой без соседних checkout; source matrix настраивается отдельным CI job/target.

## Acceptance criteria

Все проверки оформлены Arrange–Act–Assert; для каждого пункта указать исполняемый тест и фактический результат в `docs/acceptance.md`.

- [ ] **AC1.** Контракты и ownership согласованы с реализацией; core сохраняет независимость и BYOT. Все изменения публичного API и поведения описаны в migration guidance.
- [ ] **AC2.** Dataset seal → completed streaming target → grade → filesystem save/reopen/load → export проходит; dataset, adapters, projections и conversion имеют закреплённую provenance. Restore сохраняет статусы, usage, evidence и grades.
- [ ] **AC3.** Cancellation, premature EOF, terminal error, close failure и partial billed error закрывают stream, сохраняют доступные receipts/events и не дают ложного completed/pass. Проверены отсутствие повторного dispatch и выход cooperative workers.
- [ ] **AC4.** Judge error+usage, unavailable, reset failure и required capture failure не дают false pass; reset failure предотвращает вызов target. Trusted rubric не подменяется projected данными в adapter.
- [ ] **AC5.** Unknown сохраняет reservation; known zero учитывается явно; total-only не выдумывает breakdown; reservation и actual receipts используют согласованные единицы. Проверены invalid conversion и превышение bound без потери liability.
- [ ] **AC6.** Gaps, truncation, sampled и failed capture запрещают необоснованную полноту/absence pass. Outcome проверяется независимо от текста target; частичные разрешённые effects сохраняются после ошибки.
- [ ] **AC7.** Secret-marker отсутствует в сохранённых artifact bytes и sink payloads, включая nested fields, references и диагностику. Проверки privacy независимы от sampling и выполняются для обеих проекций.
- [ ] **AC8.** Экспорт передаёт отдельные оценки с полной семантикой; стабильные IDs выдерживают retry/partial delivery, changed-content conflict и host dedup. Реальный SDK sink создаёт и завершает evaluation запись/span; artifact verdict неизменен.
- [ ] **AC9.** Optional consumer CI проверяет текущие исходники и опубликованные dependencies из чистого checkout без credentials и скрытых локальных материалов. Unsupported combinations завершаются явно, ограничения отражены в отчёте.
- [ ] **AC10.** `make validate` и consumer matrix проходят; schemas/restore согласованы при их изменении. Удалены заменённые legacy пути. Пример и migration guide показывают конкретные изменения consumer-кода для completion, accounting, capture и export.

## Приёмка, релиз и closeout

После реализации запустить двух независимых субагентов на итоговом diff и ТЗ:

1. **Полнота:** таблица AC1–AC10 с доказательствами и пробелами; процент = полностью выполненные AC / 10 × 100. Частичные пункты не считать выполненными. Отдельно проверить архитектурные границы и соответствие scope issue.
2. **Корректность:** искать ошибки, гонки, утечки ресурсов/данных, false pass, потерю usage, проблемы identity/dedup и несогласованность schemas/restore. Для находок указать воспроизведение, severity и file:line. Отсутствие находок не считать доказательством отсутствия любых ошибок.

Устранить findings, повторить затронутые проверки и независимую приёмку до 100% полноты и отсутствия незакрытых найденных дефектов. Не закрывать пробелы формальным переименованием scope; реальные внешние blockers указать явно.

Release guidance: `make release-break` для существенного нового поведения, изменения публичного API или форматов. Для этого полного набора возможностей исходный выбор — `make release-break`. `make release-patch` допустим, если итоговый diff ограничился несущественными исправлениями, документацией и recipes без существенного изменения возможностей/контрактов; обосновать выбор по фактическому diff. Не задавать номер релиза вручную. Следовать `docs/release.md`, не включать посторонние изменения пользователя.

После успешной реализации и проверенного релиза опубликовать в issue closeout-комментарий и явно уведомить авторов issue. Комментарий содержит результат, ссылки на implementation/release и тесты, ограничения, короткий пример before/after и конкретно: как теперь дождаться terminal результата и закрыть stream; как задать conversion/reservation и unknown usage; как обозначить неполный capture и retention; как передавать отдельные оценки со стабильными IDs и host dedup. Даже если core API не изменился, перечислить изменения consumer glue. После комментария закрыть issue как completed; при blocker или неполной приёмке оставить открытой и сообщить причину. Публикация этого комментария входит в запуск implementation goal, а не в подготовку настоящего ТЗ.

## Goal для запуска

Реализуй `.cursor/docs/task1.md` полностью для https://github.com/skosovsky/evaly/issues/1. Начни с контрактов и сохрани универсальность, независимость и BYOT; adapters и external consumer fixtures оставь optional. Обратная совместимость не требуется. Выполни AC1–AC10, `make validate` и consumer CI matrix, обнови runnable examples и migration guidance. Затем запусти двух независимых субагентов: первый оценивает полноту по всем AC в процентах с доказательствами, второй проверяет корректность и ищет ошибки. Исправляй находки и повторяй затронутую проверку до 100% полноты и отсутствия незакрытых найденных дефектов. Выполни релиз выбранной в ТЗ make-командой с соблюдением release safety. Опубликуй closeout в issue, явно уведомь авторов о конкретных изменениях их кода и закрой issue после успешной приёмки и релиза. Если внешняя блокировка не позволяет завершить обязательный пункт, зафиксируй её и не объявляй задачу завершённой.
~~~~~~~~
