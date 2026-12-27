---
id: "0007"
title: "Task 2 — evaly: исправить дефекты контрактов, восстановления и release tooling"
status: done
priority: medium
created: 2026-10-06
---

## Зачем

Устранить нарушения контрактов, найденные при проверке 76c224a.

## Что сделать

Task 2 — evaly: исправить дефекты контрактов, восстановления и release tooling. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены критерии исходного задания, включая проверки отказов и границы применимости.

## Заметки

Результат — [1f77c06](https://github.com/skosovsky/evaly/commit/1f77c06cee6cee01050168045a6b8b92f3a60a37). Источник — `.cursor/tasks/task2-evaly-review-remediation.md`.



### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# Task 2 — evaly: исправить дефекты контрактов, восстановления и release tooling

**Статус:** задача на реализацию по итогам ревью; исправления ещё не выполнены.
**Дата:** 6 октября 2026. **Проверенный HEAD:** `76c224a97e5f03a44e87ab7ea308216a7e10d139`.
**Совместимость:** разрешены полный clear break, удаление legacy API и внутренняя реорганизация. Обратную совместимость через молчаливые fallback не добавлять.

## Вывод

Подтверждены **10 технических дефектов: 1 P1 и 9 P2**. Один из P2 ограничен публичной conformance test suite. Расхождения документации и спорные архитектурные решения вынесены отдельно; они не увеличивают счётчик runtime-дефектов.

Evaly в целом правильно выделена как независимая BYOT-библиотека. Core не зависит от agent SDK, provider clients или соседних библиотек. Observation, bounded scenarios и optimizer относятся к согласованной области evaluation. Оснований переносить их в harness или создавать ещё одну библиотеку не установлено.

Сильные стороны реализации: явные immutable records и codecs; независимые lifecycle handles; сохранение partial grading и usage; разделение качества, ошибок инфраструктуры и missingness; честные coverage denominators; repeat aggregation на уровне case; matched comparisons; сохранение holdout вне proposal feedback; отдельный semantic restore поверх wire validation. Ошибки сосредоточены в нескольких несогласованных границах, а не требуют переписывания всей библиотеки.

Работу разделили семь субагентов: execution, measurement, optimizer, evidence/storage, grading/observation, HTTP/CLI/conformance, architecture/docs/release. Интегрирующий ревьюер повторил воспроизведения и свёл пересечения. Исходники не менялись. Все временные проверки использовали `/tmp`, Go overlays либо local-only Git/HTTP fixtures.

## Проверенная база

| Проверка | Результат |
|---|---|
| `make validate GOLANGCI_LINT=golangci-lint` | Exit 0: config verification, format, vet, lint, race-тесты двух модулей, семь examples |
| Toolchain | Go 1.27.1 darwin/arm64; golangci-lint 2.14.0, соответствует pinned версии |
| Lint | 0 issues root и contracttest; правила и limits не ослаблялись |
| Schema generation в отдельный `/tmp` каталог + `diff -r` | Exit 0; все 16 schemas совпали побайтно |
| Public Go repro: budget, JSONCodec, typed-nil restore, AbsenceGrader | Дефекты воспроизведены; результаты сохранены |
| Optimizer overlay tests | PASS как доказательство плохого текущего поведения, включая `-race` |
| Adapter/conformance probes | PASS: lifecycle cleanup, no-op Claim и pre-cancelled Handler наблюдения; последние два классифицированы отдельно |
| Release fixtures | Фактический script выполнен в новых временных repos с локальными bare origins: посторонние файлы/tags и rejected push воспроизведены |

Root модуль не имеет внешних зависимостей; contracttest — отдельный test-only модуль с независимым JSON Schema validator. Часть Go tests использовала валидный cache; suite contracttest в этом запуске исполнялась заново. LLM/judge/provider accuracy, реальные production backends, distributed durability и длительный fuzz в ревью не проверялись. Отдельные benchmark claims не делаются. Ошибка первого schema-generation запуска из-за доступа к стандартному GOCACHE устранена явным `/tmp` cache; это ограничение среды, не дефект библиотеки.

Постоянные материалы: [README и команды](<ai-libs/reviews/evaly-2026-10-06/README.md>), [validate log](<ai-libs/reviews/evaly-2026-10-06/evidence/validate.log>). В raw subagent reports сохранены исходные классификации и временные пути; окончательная severity, дедупликация и scope — в этой задаче. Номера строк относятся к указанному SHA.

## Подтверждённые дефекты и приёмка

### F01 — P1: release публикует посторонние локальные файлы и tags

**Код:** [scripts/release.sh:31](<scripts/release.sh:31>), tracked-only preflight 31–35, `git add .` в 93, `git push --tags` в 114.

При чистом tracked checkout untracked `private-untracked.txt` проходит preflight, включается в release commit и публикуется через tag. Существующий локальный `scratch-local` также отправляется в remote. Подтверждено фактическим script с безобидным synthetic marker и local bare origin. Реальные GitHub remote/tags не изменялись. Это риск публикации посторонних локальных данных при обычном релизе.

**Сделать:** exact allowlist генерируемых release files и exact refspec созданных tags; исключить untracked из release независимо от чистоты tracked files. Предпочтителен disposable checkout/worktree вместе с F02; обязательна сохранность исходного HEAD/index/worktree. При нескольких refs использовать atomic push, если remote поддерживает, либо явно описанный отказ/исход. Общая release-платформа не нужна.

**AAA:** Arrange committed fixture + посторонний untracked file/local tag; Act release; Assert посторонних данных в release и remote нет, исходный checkout сохранён, созданы только задуманные root tags. Отдельно чистый happy path. Contracttest — test-only module, не новый release target.

### F02 — P2: ошибка release оставляет detached HEAD и неопубликованный tag

**Код:** [scripts/release.sh:78](<scripts/release.sh:78>), tag creation 103, push 114, restore 118.

`set -e` выходит при rejected push до возврата на исходную ветку. В fixture: exit=1, пустой branch name, локальный `v0.0.1` остался. Следующий запуск вычисляет новую версию уже с учётом неопубликованного tag. Вход из detached checkout также не имеет ясного контракта.

**Сделать:** изолировать release checkout или гарантированно восстановить исходное состояние; заранее определить допустимый исходный ref. Выдавать точный статус созданных refs и recovery path. Нельзя удалять tags вслепую при неизвестном исходе remote push.

**AAA:** Arrange local bare origin с rejecting pre-receive hook; Act release; Assert ошибка, исходное состояние сохранено, статус публикации явный, повторный запуск не пропускает версию молча и не публикует лишние refs. Проверить failure при подготовке/tag creation и explicit detached-start policy.

### F03 — P2: MemoryBudget теряет положительную liability из-за float64

**Код:** [budget.go:80](<budget.go:80>), accumulation 86, reconciliation 116.

Два корректных для текущего finite/nonnegative API входа:

- capacity=1, reserve+claim=1; новый reserve=1e-17 проходит, Used остаётся 1.
- capacity=1e16, reserve+claim=1e16; Reconcile с известным actual=1 возвращает nil и Used=0.

Сложение поглощает маленькие суммы, а `reserved-actual` теряет actual до вычитания. Mutex устраняет гонку, но не эту арифметическую ошибку. Высокая разница масштабов усиливает дефект; обычные суммы часто вызывают лишь консервативные погрешности. Вывод относится к MemoryBudget, а не ко всем host implementations.

**Сделать Spec-First:** предпочтительно явные integer quanta с checked arithmetic; альтернативно exact внутренний учёт принятых float-входов с консервативным округлением и объявленными пределами. Не добавлять epsilon к admission и не маскировать clamp-to-zero. Одно `units > capacity-used` не исправляет смешанные liabilities и reconciliation.

**AAA:** оба repro; mixed-magnitude активные reservations с reconcile/release в разных порядках; никакая положительная liability не исчезает. Сохранить idempotent reserve, exactly-once Claim, запрет Release после Claim и unknown-usage liability. Проверить concurrent accounting на точно представимых единицах.

### F04 — P2: JSONCodec портит большие числа в interface-valued JSON

**Код:** [codec.go:49](<codec.go:49>), [docs/design.md:81](<docs/design.md:81>).

`JSONCodec[map[string]any]` успешно seal-ит ID `9007199254740993`, но Value/Decode превращает его в `9007199254740992`. Dataset.Seal успешен, а RestoreDataset его собственного Record возвращает ErrCorrupt. Built-in codec обещает finite JSON и reversible canonical bytes; это обычный stock path, не вредоносный custom codec.

**Сделать:** сохранять число при generic JSON decode, например через Decoder.UseNumber; описать json.Number для interface-valued объектов. Typed int/struct decoding сохранить. Если конкретная форма входа не поддерживается, отклонять её до успешного seal. Не обещать сохранение произвольного Go dynamic type — нужен стабильный numeric value и согласованный canonical representation.

**AAA:** 2^53+1, MaxInt64, nested maps/arrays и json.Number с decimal/exponent spelling; SealSnapshot→Value→Encode и Dataset.Seal→Restore не меняют identity/value. Typed overflow остаётся ошибкой. Для лексической canonical identity отдельно проверить принятый контракт.

### F05 — P2: JSON cycle detector отвергает допустимые acyclic aliases

**Код:** [codec.go:229](<codec.go:229>), общий `map[uintptr]bool`, slices 244–251.

`v := &struct{ N int; P *int }{N:1}; v.P=&v.N` — адрес struct совпадает с первым полем, но цикла нет. `s:=make([]any,1); s[0]=s[:0]` — empty subslice разделяет адрес, не содержит детей. Стандартный JSON encoder выдаёт соответственно `{N:1,P:1}` и `[[]]`; JSONCodec возвращает ErrInvalid, вопреки поддержке acyclic pointers/slices.

**Сделать:** корректная identity посещённого узла с type/kind и slice bounds либо делегирование cycle detection штатному encoder при сохранении дополнительных необходимых проверок UTF-8. Не поддерживать вторую неполную реализацию JSON field/cycle semantics без необходимости.

**AAA:** оба aliases принимаются и round-trip проходят; настоящие self-pointer/map/slice cycles отклоняются; повторная ссылка в разных ветках не считается циклом. Согласовать с D23 про `json:"-"`.

### F06 — P2: restore entry points паникуют на typed-nil codecs

**Код:** [dataset.go:181](<dataset.go:181>), [scenario.go:109](<scenario.go:109>).

RestoreDataset и RestoreScenario проверяют только `interface == nil`, затем вызывают Identity. Typed-nil pointer реализует Codec, проходит эту проверку и паникует. Те же capabilities корректно отвергаются execution/seal preflight через ValidatePort. Два entry points объединены как одно семейство.

**Сделать:** единая structural port validation до Identity/Decode; согласовать invalid capability и unsupported nonnil identity. Не ловить все panics произвольного host code вместо исправления собственной preflight границы. Проверить аналогичные публичные store helpers отдельно (D28).

**AAA:** valid sealed input + nil interface/typed nil каждого codec → явная ошибка, без Identity/Decode и panic; failing StructuralValidator не dispatch-ится; incompatible nonnil codec → unsupported; valid roundtrip сохранён.

### F07 — P2: AbsenceGrader принимает nil predicate и паникует либо выдаёт pass

**Код:** [grader.go:198](<grader.go:198>), call 217–219, GraderFunc.Validate 63–69.

Constructor заворачивает nil `forbidden` в непустую Evaluate closure. ValidatePort принимает её. На complete evidence с matching event Assess паникует; при пустом complete evidence некорректная конфигурация может дать scored pass. Валидность собственного adapter не должна зависеть от содержимого dataset.

**Сделать:** валидируемый stock grader type или fallible constructor; reject nil predicate и некорректный kind до эффектов. Не вводить глобальный recover вокруг всех host callbacks.

**AAA:** nil predicate, complete evidence с нулём/одним matching event; ValidatePort, Assess, Run preflight и observation.Start отвергают конфигурацию до target/view/grader effects. Valid predicate работает, incomplete coverage остаётся insufficient, а не pass.

### F08 — P2: RestoreResult принимает противоречивые optimizer histories

**Код:** [optimizer/restore.go:171](<optimizer/restore.go:171>), 246–280, 353–377.

Настоящий successful Search Result независимо изменён пятью способами с пересчитанным content revision. Все варианты приняты:

1. completed + Winner, но без Holdout/HoldoutComparison;
2. пустые RoundHistory.Candidates/Received при сохранённых evaluation entries;
3. итоговый ProposalUsage=999 при нулевых usages всех rounds;
4. произвольный unrelated DispatchID;
5. evaluated entry без sealed Candidate, Quality/Comparison/Experiment, после удаления его из Ranking.

Это недостаток semantic consistency validation. Hash проверяет content integrity, не authenticity; подпись/злонамеренный producer сюда не приписываются. Приёмка уже обещает проверку внутренней согласованности сохранённого результата.

**Сделать:** один state contract live/restore; validate связи rounds→received/accepted candidates→evaluations, aggregate usage/Known, dispatch identity, обязательные artifacts для каждого state. Completed winner требует соответствующего holdout result/comparison. Legitimately stopped partial histories и invalid candidates должны оставаться допустимыми. Рассмотреть вычисление derived Ranking/States/usage вместо дублированного хранения, если это реально упрощает контракт.

**AAA:** независимые mutations настоящего результата + rehash отклоняются ValidateResult/RestoreResult; unchanged, cancellation, budget stop, rejected duplicates/invalid encodings проходят. Проверять semantic consistency, а не только старый checksum.

### F09 — P2: Search возвращает nil error и result, который сам не может восстановить

**Код:** [optimizer/search_execution.go:399](<optimizer/search_execution.go:399>), аналогичная конструкция holdout 612–617.

Evaluate ошибочно возвращает valid sealed CalibrationBaseline с чужим ExperimentID. Search сохраняет его в canonical entry **до** binding validation, правильно останавливает дальнейший dispatch, но возвращает nil error и sealed stopped/evaluation_protocol_failure. ValidateResult этого результата отвечает revision or identity conflict. Таким образом диагностическую историю неудачного поиска нельзя сохранить/восстановить по собственному контракту.

**Сделать:** проверять binding до присвоения canonical slot независимо от callback error. Сохранять только относящийся к dispatch valid partial experiment; чужой record — безопасная diagnostic category/reference или отдельное явно rejected поле с простым контрактом. Не ослаблять restore для легализации чужого measurement. Инвариант: `Search err=nil` всегда выдаёт semantic-valid Result, включая protocol failure.

**AAA:** wrong-ID result с nil error и operational error; stop/no further dispatch и persistable diagnostic result. Повторить для holdout; valid bound partial-result/error остаётся доступным. Holdout ветка в ревью подтверждена чтением кода, отдельный live repro этой ветки не заявляется.

### F10 — P2: Lifecycle conformance пропускает Cleanup при Prepare/Reset failure

**Код:** [conformance/conformance.go:190](<conformance/conformance.go:190>).

Test helper вызывает t.Fatal после Prepare/Reset error до регистрации cleanup. Подготовленный host namespace/partial handle остаётся без освобождения. Воспроизведение в намеренно падающем дочернем test process: Reset fails, marker Cleanup отсутствует. Ошибка относится к публичной test suite; runtime evaly.Run отдельно делает cleanup корректно.

**Сделать:** регистрировать t.Cleanup сразу после возврата Prepare, до проверки его ошибки; exactly once и отдельный bounded context. Timeout должен иметь явный test-only default либо настройку fixture. Не откладывать cleanup на внешний caller, когда helper сам владеет lifecycle attempt.

**AAA:** successful Prepare + failing Reset, partial Prepare failure, success и cleanup error в subprocess fixtures; cleanup вызывается ровно раз даже при Goexit, основная причина падения видима. Никакая реальная инфраструктура для теста не требуется.

## Отдельный реестр архитектуры, naming, fallback и странных решений

Ниже инженерные решения, не дополнительные доказанные production-дефекты. **Изменить** означает рекомендацию в рамках задачи; **сохранить** — осознанный контракт; **уточнить/измерить** — сначала конкретное основание. Итог по каждой строке записать явно, без молчаливого «отложили».

| ID | Место / предмет | Разбор и решение |
|---|---|---|
| D01 | StopOnInfrastructure, paired.go:103 | **Сохранить semantics, улучшить имя/GoDoc.** Остановка после final setup attempt, разрешённые setup retries заканчиваются первыми. TargetError не равен infrastructure stop; не угадывать класс ошибки по тексту. |
| D02 | Claim→cancel/projection failure | **Сохранить liability.** Claim авторизует риск, отсутствие вызова callback ещё не разрешает Release. Safe no-dispatch settlement требует отдельного доказуемого host протокола. |
| D03 | Ошибка Claim и автоматический refund | **Сохранить консервативность.** Ошибка может означать ambiguous commit. Описать host recovery, не вводить durable ledger/retry engine в core. |
| D04 | Cleanup partial Prepare, detached bounded context | **Сохранить.** Cleanup имеет отдельный статус/deadline, не гарантирует rollback. F10 привести к runtime контракту. |
| D05 | NewCapture fallback, ignored errors; runner.go:369,469 | **Упростить.** Для stable validated ports ошибка недостижима; выразить invariant/helper явно либо сохранить явный internal failure. Не использовать fallback для маскировки изменившейся policy. |
| D06 | Privacy-safe generic failure categories | **Сохранить.** setup_failure/target_failure вместо error.Error() защищают artifacts. Нужна host correlation по trial ID; diagnostics не должны скрыто включать raw outputs. |
| D07 | Фиксированные max slots/repeats/workers | **Сохранить/документировать.** Это защитные config bounds, не performance guarantee. Полные records всех slots требуют памяти; distributed scheduling снаружи. |
| D08 | No-op reflect switch + misplaced GoDoc; preflight.go:23 | **Упростить.** Оставить nil-capable kinds и default, комментарий ValidateCodecIdentity вернуть к функции. Перечисление всех scalar kinds не добавляет контракта. |
| D09 | JSON tags на callback-bearing configs | **Разделить.** Executable Config/LifecycleFuncs не являются wire records. Убрать ложное впечатление serializability; actual envelope schemas не менять случайно. |
| D10 | RunScenario timeout начинается после Encode | **Уточнить scope.** Initial encoding/final sealing не входят в cooperative execution deadline. Не прятать callbacks в detached goroutines ради фиктивного hard timeout. |
| D11 | Standalone Run и paired scheduling | **Упростить только локальные общие helpers.** Не строить workflow DSL; per-side handles, ordering и cleanup isolation сохранить. |
| D12 | MinimumQuality на lower-is-better | **Переименовать в QualityThreshold.** При lower это upper threshold; математика верна. Обновить wire/schema при break и symmetric boundary tests. |
| D13 | NumericObjective Descriptor vs GraderID/MetricName | **Изменить.** Единый источник identity; direct config и ComparisonPolicy.Resolve должны принимать один canonical reference contract. Произвольные eligibility/missingness semantics — host Objective, не ложные labels built-in. |
| D14 | CleanupFailures при quality GatePass | **Сохранить разделение, объяснить consumer gate.** Уже измеренное качество может быть валидным при failed cleanup. Product health gate задаётся явно, без подмены score. |
| D15 | measurement_contract_invalid без локализации | **Улучшить diagnostics.** Безопасные case/repeat/category, не raw callback error. Fail-closed и отсутствие fallback score сохранить. |
| D16 | Опечатка source grader → missing/inconclusive | **Уточнить.** Для built-in objective можно рано проверить planned grader; runtime missing metric не равен invalid config без metric catalog. Не выводить schema из первой удачной строки. |
| D17 | Case bootstrap, point thresholds | **Сохранить границы.** Repeats не увеличивают независимый N; thresholds не significance test. Cluster/sequential/multiple-testing механизмы добавлять только по сценарию, не ради каталога. |
| D18 | Calibrate | **Уточнить имя.** Это binary agreement/confusion report, не fit probabilistic calibrator. Возможен EvaluateBinaryAgreement; не обучать thresholds на holdout автоматически. |
| D19 | Serialized policy vs runtime Objective | **Сохранить.** Closures не сериализуются; service callback registry принадлежит host. Нужны понятные constants finite vocabulary, не plugin loader. |
| D20 | Fresh View factory — host promise | **Сохранить BYOT.** Run/SavedView/pair дают owned decode; arbitrary closure невозможно sandbox-нуть reflection clone. Не передавать target/runtime handles в Rescore. |
| D21 | graded/complete ≠ pass | **Сохранить, сделать заметным.** Dispatched GraderError — сохранённый результат; completeness не качество. Consumer смотрит Grade.Status и assertions/metrics. |
| D22 | Observation reconciliation timeout | **Уточнить нужду.** Сейчас используется observation Deadline; отдельный ReconcileTimeout вводить при реальной operational потребности. Accounting после отмены может быть необходимо; универсальный запрет post-cancel mutation не задавать. |
| D23 | Stock JSON validation видит json:"-" fields | **Согласовать при F05.** Игнорируемые cyclic/invalid UTF-8 поля отвергаются хотя не сериализуются. Предпочтение — semantics реально сериализуемых fields/tags; явно описать CustomMarshalJSON и ограничения. |
| D24 | Encode buffer lifetime / Decode isolation | **Уточнить обязательный codec contract.** Повторное использование buffer одним codec может изменить ранее полученные bytes до копии (SaveView). Либо немедленно own bytes, либо явный lifetime; identities/stability/concurrency документировать. Не считать произвольный broken host codec sandbox violation. |
| D25 | FieldPolicy map/slices сохраняются по ссылке | **Решить ownership.** Snapshot stock config при construction либо явный immutable-after-config contract. Revision сама по себе не замораживает interface/closure. |
| D26 | MarkIncomplete(reason) игнорирует reason | **Упростить signature.** Фиксированный host_incomplete сохраняет privacy; убрать мёртвый argument или заменить constrained reason enum, не сохранять произвольный error text. |
| D27 | Coverage channel completeness vs event presence | **Сохранить.** Полный канал может не иметь событий — это нужно для доказательства отсутствия. Не подменять coverage счётчиком увиденных событий. |
| D28 | Save/Load store helpers без ValidatePort | **Согласовать публичный preflight.** Nil store может panic, Export классифицирует invalid. Явно определить policy invalid capabilities по всем entry points, не только F06. |
| D29 | Reference credential filter по substring | **Сохранить предел гарантии/уточнить ergonomics.** Возможны false positives `monkey/keynote`; opaque secrets в path остаются host responsibility. Это не универсальный secret detector. |
| D30 | MemoryExport/FileStore mutable public settings | **Документировать configure-before-use** либо constructor options. Не обещать thread-safe runtime mutation; reference memory sink не production outbox. |
| D31 | FileStore local durability | **Сохранить.** fsync/hardlink/no-replace полезны; hostile filesystem swaps, network FS/cloud sync/Windows отдельно не сертифицированы. Distributed storage и ACL service не добавлять. |
| D32 | Worker status/reason raw strings | **Улучшить typed public vocabulary.** Exported constants для конечных service states, wire значения менять только намеренно. Host event kinds/revisions остаются открытыми. |
| D33 | Повторная SavedView validation на каждого grader | **Измерить.** Если hash/restore dominates, валидировать immutable record один раз и декодировать fresh view на вызов. Не кешировать mutable caller values. |
| D34 | Flush vs shutdown | **Уточнить lifecycle.** Flush не закрывает admission; сначала остановить producers, потом Flush/Cancel. CloseAndDrain добавлять только при потребности. |
| D35 | Shared grader/clock/budget при concurrency>1 | **Документировать.** Config slice copy не клонирует реализации; host обеспечивает concurrency safety или выбирает 1. Не добавлять скрытый global mutex. |
| D36 | Sampling/OutcomeDelay и deadline | **Сохранить host boundary.** Metadata delay не scheduler; worker deadline от enqueue. Observation не A/B assignment и не production permission. |
| D37 | Размер Reasons/Metrics/Pair reason | **Уточнить bounded result policy.** Counts частично ограничены, bytes не полностью. При необходимости явные limits с сохранением usage, не hidden truncation. |
| D38 | Judge retries/fallback | **Сохранить отсутствие implicit retries.** Failed grading — запись результата; replay target и смена judge требуют host policy/cost identity. |
| D39 | Winner означает calibration winner | **Сохранить и объяснить.** Это не deploy approval и не holdout pass; не выбирать заново по holdout failure. |
| D40 | Candidate/round limit → stopped | **Сохранить.** В отличие от normal exhaustion запрещает holdout по согласованному контракту. Не подменять «лучшим из увиденных» молча. |
| D41 | Candidate Parent | **Переименовать ParentRevision.** Поле содержит revision, не ID; это влияет на понимание lineage. |
| D42 | Empty proposal и Exhausted=false | **Уточнить двойной сигнал.** Empty означает exhaustion; flag нужен для последней непустой batch. Можно сократить API, сохранив однозначный terminal contract. |
| D43 | StaticProposer игнорирует Request.Maximum | **Изменить ergonomics/config validation.** Search сейчас корректно отклоняет oversized round; не обрезать candidates молча. Ранний mismatch либо явно bounded proposal. |
| D44 | RoundHistory/History/Ranking/States/usage дублируются | **Упростить или полноценно validate.** F08 показывает цену duplication. Audit representation полезно, но derived data нельзя считать независимой истиной. |
| D45 | cloneEvaluation/Record helpers игнорируют JSON errors | **Уточнить invariant/упростить.** Sealed private data сейчас делает ошибки недостижимыми; не выдавать это за доказанный loss. Явный checked/must-clone вместо silent zero при будущих изменениях. |
| D46 | EvaluationUnits — overhead liability | **Сохранить explicit unknown.** Target/grader usage внутри Evaluate отдельно; overhead без receipt не превращать в known zero. Дополнительный receipt только по реальному billing сценарию. |
| D47 | Holdout Ledger.Claim до budget authorize | **Сохранить conservative/объяснить.** Contamination может означать attempted claim, не доказанное чтение. Durable reconciliation у host; MemoryLedger process-local. |
| D48 | Split.Revision — host label | **Улучшить provenance.** Отдельные revisions datasets/baselines полезны даже до measurement. Не обещать семантическую independence из ID/disjointness; host key validator остаётся opt-in. |
| D49 | terminal Reason overwritten при нескольких failures | **Уточнить precedence.** Явный primary+bounded secondary diagnostics либо документированный порядок; без raw error serialization. |
| D50 | Metadata oversized proposals до rejection | **Задать diagnostics bounds при необходимости.** Candidate limit не ограничивает bytes результата. Total received + явная truncation лучше бесконечного audit payload; это не доказанный remote exploit. |
| D51 | Budget conformance не вызывает Claim/Release | **Дополнить обязательно.** No-op Claim adapter проходит suite и авторизует duplicates. Добавить claim-once/concurrent Claim, release-before/after-claim, idempotency/conflict/unknown usage и adversarial adapter, который suite должна отвергать. Stock MemoryBudget этим probe не обвиняется. |
| D52 | HTTP Handler вызывает callback при уже cancelled ctx | **Согласовать контракт/улучшить guard.** Client проверяет до dispatch, server нет. Pre-dispatch ctx check исключает избегаемую работу, но не hard cancellation/rollback. Current docs делегируют cooperation host, поэтому отдельно от defect count. |
| D53 | HTTP interoperability bits RichStatus/MetricScales | **Уточнить или убрать redundant flags.** Response target не содержит grader metrics; определить, что реально удостоверяет каждый capability, и что уже гарантирует version. |
| D54 | Один MaxBytes на request/response | **Сохранить до потребности разделить.** Это wire limit, не полный memory bound callback/encoding. Без нового transport policy framework. |
| D55 | Handler invalid setup →400 на каждый request | **Предпочтительно fallible NewHandler.** Static codec/callback/maxBytes проверять при construction; runtime request validation сохранить. Не выдавать server misconfig за клиентскую ошибку. |
| D56 | Общий FlagSet CLI | **Упростить.** Отвергать `compare --behavior`/`fixture --policy` как irrelevant; validate command до OpenFileStore, чтобы typo не создавал каталог. |
| D57 | Conformance hardcoded IDs/timeouts | **Документировать/узко параметризовать.** Fresh factory не гарантирует fresh external namespace. Host fixture владеет namespace; test-only timeout объявить явно. |
| D58 | Wrapper cancellation conformance | **Уточнить гарантию.** Run/Assess pre-cancel checks не доказывают in-flight cooperation target/grader. Не обещать hard deadline таким тестом. |
| D59 | Schema corpus numeric mutation через float64 | **Усилить тестовые границы.** ±1 возле MaxInt64 может не изменить число; использовать exact numeric tokens для проверок границ. Shared generator/runtime parity не заменяет независимо написанные semantic negatives. |
| D60 | Lint-driven exhaustive zero initialization | **Упростить точечно.** Нулевые поля и gigantic switches прячут инварианты; не переписывать всю библиотеку ради стиля и не ослаблять functional checks. Wire schema completeness сохранить. |

## Документация: обязательная синхронизация

Документация содержательная: подробно описаны identity, ownership, missingness, lifecycle, cancellation, stats limitations, storage durability, evidence privacy, CLI exits и семь примеров. Не требуется формальная коллекция файлов ради «best practices». Нужны следующие конкретные изменения:

- [ ] **Исправить текущие release notes:** [docs/release-notes.md:12](<docs/release-notes.md:12>) говорят о шести примерах и 219 lint findings; текущие Makefile/README и проверка дают семь и 0 issues. Пометить историческую часть датой/SHA либо обновить актуальную. Это подтверждённое расхождение документации, не ещё один runtime P2.
- [ ] `.cursor/task/README.md` и [feature-specs/evaly.md](<ai-libs/feature-specs/evaly.md>) не должны оставлять читателю актуальное «реализация не начата». Сохранить исторические решения, рядом поставить точный текущий статус и ссылку на эту задачу. Исторические validation reports не переписывать как новые гарантии.
- [ ] GoDoc публичных RunPlan, ScenarioPlan/Record, optimizer Config/Result/ports: zero values, ownership, concurrency, callback stability, cancellation scope, sentinel errors и errors-as-result vs return-error. Вернуть misplaced ValidateCodecIdentity comment к функции.
- [ ] Минимальный end-to-end runnable quickstart: sealed dataset → lifecycle/target → capture/projection → grader → Run → explicit gate. Уже существующие подробные examples сохранить; не плодить ещё семь похожих сценариев.
- [ ] Concurrency matrix для codecs, grader/target ports, stock policies, MemoryBudget/FileStore, observation worker; отделить immutable records от mutable config и host-owned adapters.
- [ ] Уточнить release host portability: `sed -i ''` — BSD syntax; либо portable editing для Linux/macOS, либо честный macOS-only release contract. Не объявлять проверку GNU sed выполненной: она не выполнялась.
- [ ] Migration guide итогового break: numeric units/codec representation, constructors, renamed fields, serialized revisions при их изменении. Выбрать одну authoritative contract версию; не добавлять legacy readers «на всякий случай».
- [ ] Хранить устойчивые краткие verification records (command, outcome, SHA, limits); `/private/tmp` log paths не являются долговечными доказательствами. Большие временные логи не превращать в пользовательскую API-документацию.

## Независимость и границы

| Evaly владеет | Host / соседние библиотеки владеют |
|---|---|
| Dataset/case/trial/experiment identities и lifecycle измерения | Domain fixtures, sandbox/side-effect isolation и cleanup implementation |
| Grader protocol, calibration report, measurement/gates | Значение domain score, judge/provider, rubric content и product thresholds |
| Capture/projection, immutable permitted artifacts, rescore | Доступ к данным, retention, secrets classification, credentials |
| Bounded optimizer и holdout protocol | Candidate generation/domain, deploy/promotion, production model selection |
| Evaluation scenario driver contract и observation worker | Agent loop, Ask/Plan/Action, business workflows, traffic sampling/scheduling |
| Budget reservation protocol и local reference adapter | Pricing, billing accuracy, distributed ledger/recovery |
| Optional HTTP bridge и artifact compare CLI | Auth, retries/backoff/idempotency external effects, universal replay harness |
| Evaluation evidence export | metry — observability; guardy — product guardrails; другие libs — свои функции |

Optimizer, observation и scenarios уже входят в согласованный EVL-001…007 scope. Их optional характер не означает незавершённую поставку и не требует отдельных модулей без dependency/version причины. Бинарные arbitrary domain codecs не обещаны: canonical JSON constraint — явный формат артефактов, совместимый с BYOT типов, если codec contract честен.

## План реализации

1. **Spec-First:** определить numeric accounting contract (F03), generic JSON representation/ownership (F04/F05/D23/D24), state table optimizer live/restore (F08/F09), единообразный preflight (F06/F07/D28).
2. **Release safety:** F01/F02 вместе; локальные fixtures, без реального release для приёмки.
3. **Core correctness:** F03–F07, затем regression tests и миграция codecs/API.
4. **Optimizer artifacts:** F08/F09; выбрать, какие данные derived, обеспечить valid partial histories без легализации чужих records.
5. **Conformance и adapters:** F10, D51/D59; затем согласованные API cleanup D52–D58.
6. **Локальное упрощение и docs:** принять/отклонить решения реестра с основанием, устранить текущую documentation drift. Optimizations D33 и объединение scheduler/clone helpers только после нужных измерений.

## Definition of Done

- [ ] F01–F10 исправлены. Для каждого сохранён behavioral repro старого дефекта и AAA regression test нового контракта. Compile error из-за clear break на старом SHA не считается доказательством дефекта.
- [ ] D01–D60 рассмотрены: принятое решение и причина записаны. Сохранённые необычные semantics объяснены пользователю библиотеки; необоснованная инфраструктура не добавлена.
- [ ] Любой успешно возвращённый sealed dataset/search/scenario корректного supported типа проходит свой restore; rejected host outputs сохраняются только как явно неавторитетные diagnostics.
- [ ] MemoryBudget не теряет принятую liability; никакого epsilon-based overspend. Conformance отвергает no-op Claim и корректно освобождает environments при failure.
- [ ] `make validate` проходит с pinned lint в обоих модулях; все семь examples запускаются. Independent schema drift/corpus и semantic-negative tests проходят, revisions обновлены только намеренно.
- [ ] Addressed race/edge/fuzz checks для numeric/canonicalization/restore и meaningful adversarial state mutations пройдены. Дорогие проверки не повторяются без изменения затронутого контракта.
- [ ] Release fixtures проверяют untracked, unrelated tags, rejected push, cleanup/retry и exact root-only refs; реальная публикация не требуется.
- [ ] Docs/GoDoc/quickstart/migration/release notes согласованы с итоговым кодом и ограничениями проверки. Нельзя объявлять scripted judge тесты доказательством live LLM quality.
- [ ] Независимость сохранена: никакой обязательной зависимости на harness/provider/соседние libs; никакой production permission или автоматического deployment в evaly.

## Первичные технические ориентиры

- [encoding/json Unmarshal](https://pkg.go.dev/encoding/json#Unmarshal): generic interface numbers декодируются в float64; сохранение точных чисел в stock codec — отдельная обязанность evaly согласно её reversible contract. [Decoder.UseNumber](https://pkg.go.dev/encoding/json#Decoder.UseNumber) — доступный механизм, а не автоматическое решение всех canonicalization вопросов.
- [Go doc comments](https://go.dev/doc/comment): комментарии должны описывать declaration и использоваться в документации API; перенос ошибочно размещённого comment и ownership GoDoc не требует нового runtime abstraction.
- [Git push](https://git-scm.com/docs/git-push): `--tags` публикует все tag refs; exact refspec и отдельная atomic semantics дают основание для исправления F01.

Это локальное ревью проверенного SHA, а не сертификат отсутствия всех ошибок или полного покрытия современных исследований evaluation.
~~~~~~~~
