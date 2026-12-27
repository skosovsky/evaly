---
id: "0005"
title: "Универсальный ограниченный поиск с objective и feedback"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Ограничивать число попыток поиска и учитывать обратную связь.

## Что сделать

Универсальный ограниченный поиск с objective и feedback. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены условия приёмки из исходного задания и общие требования серии.

## Заметки

Результат — [20db80e](https://github.com/skosovsky/evaly/commit/20db80e25ffb30ffd20e3df293d4ad7cb70c9799). Источник — `.cursor/task/04-extensible-optimizer.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.
[Общие требования серии](../history/acceptance-series.md).

### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# 04. Универсальный ограниченный поиск с objective и feedback

Статус: todo. Приоритет: следующий. Зависимости: 01, 03. Общие правила: [README](README.md).

## Проблема в текущем коде

`optimizer/search.go` уже сохраняет immutable typed candidates, splits, budget и holdout ledger. Однако `Propose` вызывается один раз до оценок; `ProposalRequest` не содержит feedback. `entry.Quality` берётся из `MeanPassRate`, ranking жёстко сортирует его по убыванию. Проверка split сравнивает case IDs, поэтому одинаковые задачи под разными ID или связанные сессии не обнаруживаются.

Это расширение возможностей optional package, а не утверждение, что текущий documented enumeration нарушает свой контракт.

## Результат и контракт

Предоставить небольшой bounded search protocol. Host владеет типом candidate, алгоритмом предложения и смыслом objective; evaly владеет immutable history, лимитами, оценкой через существующие ports и запретом утечки holdout через свои inputs.

1. Использовать objective/measurement contract из 03 вместо зашитого MeanPassRate. Разделить качество, eligibility и feasibility по host constraints. Отдельно обозначить лучший измеренный candidate и candidate, допустимый к выбору по политике; высокий score не должен обходить обязательное ограничение. Определить детерминированное разрешение ties и его revision.
2. Ввести bounded rounds с типизированным proposal request, содержащим только training/calibration и разрешённый feedback предыдущих завершённых оценок. Feedback: candidate lineage, measurements, failure/missingness reasons и разрешённые evidence references при явной host projection. Не передавать raw output/secrets или доступ к target/environment.
3. Алгоритм модификации candidate остаётся в host proposer. Поставить простой deterministic reference proposer и static enumeration через тот же протокол. Не реализовывать GEPA/DSPy/эволюционный алгоритм, prompt templates или vendor client внутри evaly.
4. Ограничить candidates, rounds, elapsed time, proposal/target/grader budget. У каждого proposal round и evaluation — уникальная dispatch identity; повторная identity не оплачивает новый вызов. Сохранять partial history и usage после error/stop. Stop запрещает новые proposal/evaluation/holdout вызовы.
5. Selection работает на calibration. Holdout запускается после фиксации winner; его labels, measurements и traces не входят в proposal feedback и не запускают новый selection round в этом search. Reuse фиксируется ledger, загрязнённый holdout не обозначается независимым.
6. Добавить host-controlled split validation по group/content keys либо typed validator port с revision. Не пытаться автоматически определять семантические дубликаты. ID disjointness остаётся необходимой технической проверкой, но не достаточной гарантией. Пример должен использовать разные содержательные cases, а не одинаковый input под тремя ID.
7. Сохранить `Candidate[T]` и caller codecs. Search identity включает objective/constraints/proposal/split/stop revisions и порядок rounds. Restore/serialization должны сохранять новые результаты без доменной модели recipe/prompt.

## Приёмка

- [ ] Static candidates и proposer используют единый путь учёта, ranking и stop semantics.
- [ ] Двухраундовый deterministic пример: второй proposal зависит от failure первого, улучшенный candidate оценивается обычным experiment; весь feedback и lineage проверяемы.
- [ ] Примеры минимум с двумя различными typed candidate domains показывают отсутствие привязки к prompt/model recipe.
- [ ] Lower-is-better objective и host constraint дают ожидаемый выбор; incomplete и infeasible candidates не становятся пригодным winner. Политика отсутствия допустимого winner явная.
- [ ] Spy proposer не получает holdout dataset, labels или результаты ни в одном round. Отказ holdout не запускает скрытый подбор следующего candidate.
- [ ] Round/candidate/time/budget stop блокирует последующий dispatch, сохраняет уже полученные partial results и usage; повторный ID не обходит budget claim.
- [ ] Host group validator обнаруживает пересечение связанных cases с разными ID; без такого validator независимость не заявляется.
- [ ] Conformance, examples/optimizer, search wire schemas, README и design обновлены; old one-shot API удалён без wrapper для совместимости.

## Границы

Не строить обучение модели, gradient optimizer, универсальный Pareto engine, domain-specific repair, agent memory, распределённый search или production promotion. Сложный алгоритм может жить в host через proposer/objective ports. Durable ledger и политика использования результатов остаются у host.
~~~~~~~~
