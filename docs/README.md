# Документация Evaly

Для первого запуска прочти [AGENTS.md](../AGENTS.md), выполни `make setup`,
`make check` и `make run`. Дальше выбери нужный маршрут.

| Вопрос | Материалы |
|---|---|
| Что делает библиотека | [Пример](quickstart.md), [карта модулей](architecture.md), [проектирование](design.md) |
| Как запускается цель | [Исполнение](execution-contract.md), [подготовка](preflight.md), [конкурентность](concurrency.md), [бюджет](budget.md) |
| Какие данные можно сохранить | [События](evidence-contract.md), [кодеки](codecs.md), [форматы](wire-contract.md), [схемы](../schemas/) |
| Как измерять результат | [Метрики](measurement-contract.md), [парные сравнения](paired-contract.md), [калибровка](calibration-contract.md), [поиск](search-contract.md) |
| Как подключить приложение | [Интеграция](integration-contract.md), [композиция SDK](composition-contract.md), [действия](workflow-contract.md), [HTTP](http-protocol.md), [CLI](cli-contract.md) |
| Как проверять | [Матрица](verification.md), [соответствие адаптеров](conformance-contract.md), [отдельные проверки провайдера](live-integration.md) |
| Как обновить версию | [Публикация](release.md), [регламент](release/runbook.md), [артефакты](migration.md), [переход на v0.5.0](releases/v0.5.0/NOTICE.md) |
| Где зафиксированы решения | [Модули](decisions/0001-modules.md), [старые архивы](decisions/0002-archives.md), [решения T09](local-remediation-decisions.md) |

[Аудит и параметры облачного окружения](ai-native-audit.md)

## Задачи

Перед началом выбери свободный четырёхзначный номер в [tasks/](tasks/).
Один файл на задачу, имя `NNNN-kratkoe-imya.md` латиницей. Строковый ID
сохраняет ведущие нули. Пример новой карточки приведён ниже.

```markdown
---
id: "0027"
title: Проверить пример из нового приложения
status: todo
priority: medium
created: 2026-12-27
---

## Зачем
Проверить, что публичный пример не зависит от локальных replace.

## Что сделать
Скопировать пример в новый Go-модуль и подключить опубликованный тег.

## Критерии готовности
ExampleRun проходит с GOWORK=off. Версия ядра совпадает с выбранным тегом.

## Заметки
Сохранить команду, версию и ссылку на коммит.
```

Укажи фактическую дату создания и приоритет high, medium или low. Обновляй
status от todo к in-progress и done. Если работа остановлена, используй blocked
и укажи причину. В конце добавь в заметки ссылку на коммит реализации и результат проверок.
Новые решения оформляй в decisions/ с контекстом, решением и последствиями.

## Перенесённые задания

Список ниже отражает завершённые работы. Для перенесённых карточек medium —
нейтральный приоритет архива. Первоначальные приоритеты внутри заданий сохранены.
Дата серии v0.5.0 взята из имени исходного каталога. Тексты даны как исторические
цитаты. Локальные пути сокращены, конечные пробелы убраны. Указанные в них
внешние отчёты и журналы не требуются для разработки. Общие материалы вынесены
в [первую серию](history/acceptance-series.md) и [выпуск v0.5.0](history/clear-break.md).

- [0001 · Задача 1: реализовать evaly — независимое измерение качества](tasks/0001-typed-evaluation.md)
- [0002 · Целостное выполнение, изоляция и сохранение оценок](tasks/0002-execution-and-assessments.md)
- [0003 · Сохранность evidence и исполняемые wire-контракты](tasks/0003-evidence-and-wire-contracts.md)
- [0004 · Достоверное и расширяемое измерение качества](tasks/0004-measurement-and-comparison.md)
- [0005 · Универсальный ограниченный поиск с objective и feedback](tasks/0005-extensible-optimizer.md)
- [0006 · Сквозная приёмка, conformance и универсальный CLI compare](tasks/0006-integration-and-acceptance.md)
- [0007 · Task 2 — evaly: исправить дефекты контрактов, восстановления и release tooling](tasks/0007-remediation.md)
- [0008 · Завершённое исполнение, достоверный capture и экспорт оценок](tasks/0008-streaming-recipes.md)
- [0009 · Evaly: стоимость artifact ID validation и JSON-копий evidence / saved views](tasks/0009-performance-memory.md)
- [0010 · Подготовить evaly к полному clear break и команде make release](tasks/0010-release-contract.md)
- [0011 · Согласовать Go и проверить все три графа зависимостей](tasks/0011-toolchain.md)
- [0012 · Обновить SDK рецептов и воспроизвести конфликт OTel](tasks/0012-recipes-sdk.md)
- [0013 · Устранить зависимость вердикта от порядка повторов](tasks/0013-measurement.md)
- [0014 · Остановить допуск сразу после инфраструктурного сбоя](tasks/0014-stop.md)
- [0015 · Отделить исходы исполнения от качества в отчёте](tasks/0015-report.md)
- [0016 · Пересчитать сохранённые сравнения вне рабочего хранилища](tasks/0016-rebuild.md)
- [0017 · Дать переносимый первый пример и исключить повтор POST из-за перенаправления](tasks/0017-consumer.md)
- [0018 · Проверять фактические последствия всех попыток](tasks/0018-effects.md)
- [0019 · Проверить порядок, аргументы и кратность действий на типах хоста](tasks/0019-actions.md)
- [0020 · Переоценить сохранённые ответы единым пакетом с проверкой происхождения](tasks/0020-rescore-batch.md)
- [0021 · Сравнить две переоценки без изменения исходного вердикта](tasks/0021-rescore-compare.md)
- [0022 · Связать расход, результаты и телеметрию в recipes](tasks/0022-observation.md)
- [0023 · Проверить шесть интеграций на одном внешнем сценарии](tasks/0023-workflow-recipes.md)
- [0024 · Показать скрытые регрессии и проверить согласие разметчиков](tasks/0024-quality.md)
- [0025 · Перенести разрешённое наблюдение в проверяемый набор](tasks/0025-dataset.md)
- [0026 · Проверить полный переход v0.4.3 → v0.5.0 и подготовить NOTICE](tasks/0026-notice-and-acceptance.md)

## Что устарело

[Первичная приёмка](acceptance.md), [протоколы запуска](validation.md),
[старые заметки о релизах](release-notes.md), [аудит](remediation-audit.md),
[план исправлений](remediation-plan.md), [контракты исправлений](remediation-contracts.md),
[перепроверка](remediation-verification.md) и [проверка поиска](optimizer-remediation.md)
относятся к указанным там ревизиям. Упоминания make validate, локальных логов
и прежних форматов не относятся к текущей установке. Для общих таблиц SDK из
composition-contract.md и verification.md источником проверки служит матрица
в contracttest. Текущие команды собраны в [verification.md](verification.md).
