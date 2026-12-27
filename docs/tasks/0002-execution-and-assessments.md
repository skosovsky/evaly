---
id: "0002"
title: "Целостное выполнение, изоляция и сохранение оценок"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Разделить состояние запусков и сохранять результаты при частичных ошибках.

## Что сделать

Целостное выполнение, изоляция и сохранение оценок. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены условия приёмки из исходного задания и общие требования серии.

## Заметки

Результат — [4d0d8f3](https://github.com/skosovsky/evaly/commit/4d0d8f36a986c8ddbc1e913f388b7610a5b95590). Источник — `.cursor/task/01-execution-and-assessments.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.
[Общие требования серии](../history/acceptance-series.md).

### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# 01. Целостное выполнение, изоляция и сохранение оценок

Статус: todo. Приоритет: высокий. Общие правила: [README](README.md).

## Проблема в текущем коде

- `runner.go`, `Run`: `OutputCodec` проверяется на nil, но пустая codec identity обнаруживается при финальном `freezeExperiment`. Target уже мог выполнить эффект, после чего caller получает пустой Experiment с `ErrInvalid`.
- `runner.go`, worker loop и `runTrial`: `Dataset.Cases()` вызывается ради одного case на каждом attempt и перед каждым grader. `dataset.go`, `Cases` клонирует и декодирует весь набор. Подготовка имеет квадратичный рост по числу cases.
- `grader.go`, `Assess`: один `View` с общими map/slice/pointer передаётся нескольким graders. Изменение первого grader влияет на второго и caller. `Run` и `Rescore` уже используют отдельное декодирование, но публичные пути не дают одинаковой гарантии.
- `grader.go`, `CheckPair`: нет проверки cancellation перед dispatch, а error/invalid judgment заменяет ответ на abstain, теряя известный usage.
- `observation/worker.go`, `evaluate`: grades накапливаются локально, Assessment присваивается только после всего цикла. Отказ budget второго grader или ошибка reconciliation выбрасывают первую уже оплаченную оценку.
- `runner.go`, `StopOnInfrastructure` реагирует только на setup/usage errors; семантика cleanup/grader failures не определена достаточно явно. `scenario.go` сохраняет seed, но `ScenarioStep.Step` его не получает.

## Результат и контракт

Сделать единые гарантии выполнения для контролируемого запуска, публичного grading, offline rescore и online worker. Невалидная конфигурация отвергается до эффектов; произошедшее выполнение сохраняется независимо от успешности следующих шагов.

1. Ввести общий preflight для проверяемых до запуска структурных инвариантов: identities codecs/ports, policy revisions, планы, поддерживаемые enum, grader IDs и согласованность конфигурации. Применить до Prepare/Reset/target/judge/proposal dispatch в соответствующих entry points. Ошибки runtime callback не выдавать за обнаруживаемые заранее ошибки конфигурации. Не делать платные пробные вызовы для валидации.
2. Добавить точечное получение immutable case. Каждый target attempt и grader получает свежие декодированные доменные значения, но другие cases не декодируются. Не сохранять изменяемые decoded domain objects в общем кеше. Удалить повторные полные обходы и игнорируемые ошибки декодирования.
3. Выбрать один явный контракт изолированного grading input на основе codecs/сохранённого view либо typed snapshot factory. Применить его к `Assess` и pairwise grading; не оставлять старую небезопасную сигнатуру ради совместимости. Snapshot factory не должна получать capability запуска target. Сохранить границу sanitizing projection.
4. Спроектировать partial assessment: перечисленные запланированные graders, выполненные результаты, явные причины пропуска/остановки, отдельная полнота assessment. Все полученные grades и валидный известный usage сохраняются при последующем budget/deadline/reconciliation error. Частичный результат имеет canonical revision и lineage, но не считается полным успешным измерением. Не смешивать отсутствие dispatch, abstention и неизвестный usage.
5. Перед каждым pairwise dispatch проверять context; после первого cancellation второй judge не вызывается. Сохранять валидный usage даже при error/invalid preference. Reservation/claim/reconcile семантика не должна освобождать liability уже выполненного вызова.
6. Явно определить stop policy для setup, cleanup, grader и usage failures. Сохранить раздельные quality/execution/cleanup statuses. Для уже выполняющихся callbacks — cooperative cancellation; для undispatched trials — явная запись причины. Не добавлять автоматические retries target с побочными эффектами.
7. Передавать scenario driver типизированный execution context с seed/mode/step либо эквивалентный явно документированный вход. Seed влияет на доступную driver конфигурацию, но не обещает детерминизм внешнего провайдера. Обновить scenario identity и conformance при изменении контракта.

## Приёмка

- [ ] Output codec с пустой identity отвергается; счётчики Prepare/Reset/target/judge равны нулю. Другие preflight ошибки проверены без dispatch.
- [ ] После реально выполненного callback последующие ошибки сохраняют валидные собранные результаты и причины неполноты; выход не маскирует их пустым успешным объектом.
- [ ] Два grader по 1 unit при budget=1 возвращают первую оценку и её usage, второй не запускается; результат явно partial/budget exhausted. Аналогично проверены deadline и reconcile error после первого результата.
- [ ] Мутирующий grader не меняет input/reference/output/evidence следующего grader или caller. Та же гарантия проверена для forward/reverse pairwise.
- [ ] Уже отменённый CheckPair вызывает judge 0 раз; cancellation после первого — 1 раз. Известный usage при ошибке сохранён.
- [ ] Counting codec показывает линейное число decode по N при фиксированных repeats/graders/attempts; benchmark для нескольких размеров dataset фиксирует allocations и время без flaky time-threshold assertions.
- [ ] Target mutation, setup retry, cleanup failure, unknown usage и context cancellation не нарушают identity/budget/isolation. Stop policy проверена на `SerialShared` и `Isolated`.
- [ ] Scenario driver получает объявленный seed и step; replay не выдаётся за повторный запуск внешних эффектов без соответствующего execution record.
- [ ] Обновлены schemas/restore/validation, `conformance`, `observation`, `optimizer` и примеры, затронутые clear break.

## Границы

Не вводить sandbox, durable execution, distributed queue, undo эффектов или universal agent state. MemoryBudget остаётся локальным reference adapter. Работа с `OutcomeRefs` и evidence — задача 02; objective/statistics — 03.
~~~~~~~~
