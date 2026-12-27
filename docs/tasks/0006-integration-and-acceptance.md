---
id: "0006"
title: "Сквозная приёмка, conformance и универсальный CLI compare"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Проверить сценарии потребителя через CLI и общие тесты адаптеров.

## Что сделать

Сквозная приёмка, conformance и универсальный CLI compare. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены условия приёмки из исходного задания и общие требования серии.

## Заметки

Результат — [6ba22e4](https://github.com/skosovsky/evaly/commit/6ba22e477cd33557b0acac1d3804c8e7c2ed9b67). Источник — `.cursor/task/05-integration-and-acceptance.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.
[Общие требования серии](../history/acceptance-series.md).

### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# 05. Сквозная приёмка, conformance и универсальный CLI compare

Статус: todo. Приоритет: завершающий. Зависимости: 01–04. Общие правила: [README](README.md).

## Проблема в текущем коде

- `conformance/conformance.go`, `Target` проверяет happy path и pre-cancel, но не «эффект выполнен, затем ошибка». Текущий HTTP evidence defect прошёл существующий набор.
- `cmd/evaly/main.go` использует `fixtures.Gate()` при compare и печатает calculation fixture replay для каждого trial независимо от исходного target.
- Примеры демонстрируют отдельные протоколы на scripted targets. Нет одного сквозного сценария, соединяющего несколько действий, проверку фактического эффекта, ошибку после эффекта, повторную оценку и gate.
- Исторические `docs/reviews/*`, `docs/acceptance.md`, `docs/validation.md` не являются доказательством корректности нового состояния после clear break.

## Результат и контракт

Проверить новые гарантии на композиции существующих ports и сделать CLI compare пригодным для артефактов произвольного target. Не превращать библиотеку в платформу запуска агентов.

1. Добавить reference многошаговый target в examples/test fixtures: минимум два инструмента, typed state, проверяемое внешнее состояние, controlled tool error и ошибка после совершённого действия. Target остаётся consumer evaly, а не встроенным agent runtime. Сценарии должны различать текстовый ответ, реальный outcome, trajectory и полноту evidence.
2. Прогнать тот же поведенческий контракт in-process и через HTTP adapter. Проверить сохранение evidence/usage на target error, отсутствие доказательства absence при разрыве связи, lifecycle isolation, budget stop и cancellation. Сопоставлять семантику, а не требовать одинаковых timestamps/transport metadata/digests разных запусков.
3. Продолжить сценарий через artifact publication/reopen, offline rescore без target capability, online partial assessment и сравнение baseline/candidate. Изменение grader revision создаёт новую assessment lineage, не меняет исходный experiment.
4. Расширить общую conformance suite failure-after-effect и partial-result cases для Target, Grader/PairJudge, Evidence, Export и Proposal. Fault injection задаётся host test factories; не жёстко привязывать suite к calculation/CRM типам.
5. CLI compare должен принимать явную versioned policy и поддерживаемое сериализуемое описание measurement из 03; не выбирать скрыто `fixtures.Gate()`. Произвольные Go callbacks через JSON CLI не поддерживаются: для них остаётся library API, неподдерживаемый objective CLI явно отвергает.
6. Убрать fabrication replay commands. Для произвольного target печатать trial/case/revision/seed и необходимые host сведения; runnable command допустима только если явно предоставлена/поддерживается для этого fixture. Fixture CLI может остаться демонстрацией. Сохранить документированные exit codes pass/fail/inconclusive/invalid-or-infrastructure.
7. Обновить README, design, package docs, acceptance и validation под фактический новый scope. Описать clear break и неподдерживаемые старые версии без миграционного слоя. Исторические отчёты оставить явно историческими; новый отчёт ссылается на исполняемые тесты текущего дерева.
8. Описать opt-in live проверку с реальным host agent/judge через те же ports: какие inputs/версии/usage/результаты сохраняются и что считается проверкой интеграции. Она не должна требовать vendor SDK в core или секретов в CI. Если credentials отсутствуют, отметить live-проверку как не выполненную; scripted suite не выдавать за проверку точности LLM. Не делать платные внешние вызовы автоматически.

## Приёмка

- [ ] Сквозной сценарий показывает: уверенный текст без требуемого эффекта не проходит outcome grader; разрешённый альтернативный путь может пройти без жёсткого совпадения всей последовательности tools.
- [ ] Ошибка после действия сохраняет само действие и usage. Неполная доставка evidence исключает успешное доказательство отсутствия запрещённого действия.
- [ ] Сохранённые artifacts перечитываются; rescore не вызывает target/tools/lifecycle, сохраняет родительскую revision и не изменяет старый verdict.
- [ ] Один host conformance contract исполняется для in-process и HTTP; для каждого нового port есть reference adapter, включая negative cases.
- [ ] CLI subprocess tests принимают пользовательскую policy, возвращают все четыре exit classes, отвергают unsupported measurement и не печатают ложную fixture replay команду для чужого target.
- [ ] Все шесть прежних примеров адаптированы, новый сквозной пример запускается offline без ключей; нет legacy compatibility branches.
- [ ] Выполнены root и contracttest проверки, schema drift check, `make validate` и все runnable examples. В отчёте указаны команды, toolchain и фактические limitations; нехватка диска/сети не записана как PASS.
- [ ] Отдельно указано, выполнялась ли live проверка и что она доказывает. Нет утверждений об injection immunity, качестве LLM judge или production durability на основании synthetic tests.

## Границы

Не добавлять dashboard, annotation queue, production traffic sampler, scheduling, streaming RPC, vendor integration marketplace или запуск произвольного кода из CLI policy. Не требовать улучшения реального LLM score как условия корректности инфраструктуры: это отдельная задача host eval dataset и judge calibration.
~~~~~~~~
