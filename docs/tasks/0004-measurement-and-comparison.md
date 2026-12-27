---
id: "0004"
title: "Достоверное и расширяемое измерение качества"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Сравнивать результаты с одинаковыми целями и расписанием повторов.

## Что сделать

Достоверное и расширяемое измерение качества. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены условия приёмки из исходного задания и общие требования серии.

## Заметки

Результат — [4151f29](https://github.com/skosovsky/evaly/commit/4151f290d951f02b21b6acb361d5d8bdddbf4820). Источник — `.cursor/task/03-measurement-and-comparison.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.
[Общие требования серии](../history/acceptance-series.md).

### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# 03. Достоверное и расширяемое измерение качества

Статус: todo. Приоритет: следующий. Зависимости: 01, 02. Общие правила: [README](README.md).

## Проблема в текущем коде

- `comparison.go`, `Compare`: coverage проверяется отдельно для сторон; для regression достаточно одного matched case. При 100 eligible, 50 scored с каждой стороны и пересечении в 1 case возможен pass с вырожденным interval.
- `aggregate` и `Compare` зашиты под `AssertionOutcome`/`assertion_pass_rate`, несмотря на `Grade.Metrics` с именем, шкалой и направлением. Числовая агрегация сейчас документирована как host policy — её отсутствие не объявлять старым багом; эта задача вводит явный extension contract.
- `runner.go`, `RunPaired`: меняется порядок целых экспериментов по seed, но baseline/candidate не перемежаются по cases. Временной дрейф может смешиваться с эффектом варианта.
- `grader.go`, `Calibrate`: есть binary disagreement и coverage, нет confusion matrix или разрезов ошибок judge.

## Результат и контракт

Сохранить простой assertion-based reference path и добавить явное, версионируемое описание того, что измеряется и на каких данных допустим gate. Не выдавать продуктовые пороги за статистическую значимость.

1. До реализации определить минимальный metric/objective protocol для выбора и сведения сопоставимых case-level measurements. Он должен сохранять identity, unit, scale, direction, eligibility/missingness и aggregation revision. Host задаёт доменный смысл; evaly валидирует совместимость и сохраняет provenance. Конкретную Go-сигнатуру выбрать после проектирования, без универсального expression DSL.
2. Дать работающий assertion-pass reference objective и numeric reference objective с явной шкалой. Не превращать неизвестные/неприменимые значения в 0, не нормализовать автоматически разнородные шкалы, не усреднять latency/currency с quality. Usage и latency можно использовать лишь при явно имеющемся измерении и согласованных units, не додумывать их из reason codes.
3. Добавить минимальное число matched independent cases и minimum matched coverage. Знаменатель matched coverage — общий eligible набор совместимых экспериментов; missing trials не уменьшают его. Недостаточная мощность по объявленным порогам даёт inconclusive, а несовместимость — invalid. Порог независимых cases выбирает host; число repeats не увеличивает число независимых единиц.
4. В report сохранять coverage обеих сторон, matched count/coverage, исключённые cases с причинами, objective identity, единицу анализа и ограничения uncertainty. В confidence interval и regression gate использовать согласованное matched множество.
5. Перепроектировать paired execution как воспроизводимое перемежение по case/repeat, с seeded порядком сторон, отдельными lifecycle handles и явным schedule provenance. Сохранять bounded concurrency и budget, не обещать строгую одновременность. Shared/non-isolated окружения не давать интерпретировать как независимый controlled comparison.
6. Расширить calibration binary judges: TP/TN/FP/FN, unreviewed/error/abstain counts, coverage и показатели с явными знаменателями. Host может передать slice/group labels; результаты по срезам не должны раскрывать raw inputs. При нулевом знаменателе — unavailable, не выдуманный 0 или 1. Несогласие людей не оценивать без соответствующих human labels.
7. Не объявлять совпадение case IDs доказательством независимости. Document host ответственность за group/time/content split и correlated cases. Cluster bootstrap, sequential tests и multiple-comparison correction не реализовывать без отдельного требования; ограничения указать явно.

## Приёмка

- [ ] Пример с 100 eligible и одной matched парой получает inconclusive при политике, требующей больше одной пары; отчёт показывает действительные знаменатели.
- [ ] Repeats не увеличивают independent N. Missing grader/target/setup outcomes не улучшают coverage и не становятся нулевыми scores.
- [ ] Numeric objective поддерживает higher/lower direction; несовместимые units/scales/revisions и невалидные значения отвергаются. Assertion objective даёт ожидаемые исходы существующих fixtures.
- [ ] Один и тот же matched набор используется для reported delta и bootstrap. Degenerate/empty intervals имеют явную причину; product threshold не назван significance test.
- [ ] Fake target фиксирует реальный порядок paired dispatch: есть перемежение, изоляция, reproducible schedule при одинаковом seed и предусмотренной concurrency; cancellation сохраняет уже выполненные trials.
- [ ] Calibration с преднамеренными false positives/negatives и missing labels выдаёт проверяемую confusion matrix и coverage; zero denominator не маскируется числом.
- [ ] Новые measurement/calibration ports покрыты conformance, wire schemas и examples. Старая hardcoded ветка не остаётся параллельным обходом нового контракта.

## Границы

Не включать causal inference engine, production A/B service, автоматическую оценку representativeness, dashboard или domain rubrics. Никаких встроенных понятий «хороший prompt», «правильный агент», «верная бизнес-метрика». Optimizer использует результат этого контракта в задаче 04.
~~~~~~~~
