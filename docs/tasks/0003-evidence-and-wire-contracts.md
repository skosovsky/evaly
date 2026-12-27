---
id: "0003"
title: "Сохранность evidence и исполняемые wire-контракты"
status: done
priority: medium
created: 2026-12-27
---

## Зачем

Сохранять происхождение наблюдений при записи и чтении артефактов.

## Что сделать

Сохранность evidence и исполняемые wire-контракты. Исходные требования сохранены ниже в разделе «Текст задания».

## Критерии готовности

Выполнены условия приёмки из исходного задания и общие требования серии.

## Заметки

Результат — [2b10c75](https://github.com/skosovsky/evaly/commit/2b10c75953d88fc4b66bbd37501495db4fb42f52). Источник — `.cursor/task/02-evidence-and-wire-contracts.md`.
Дата карточки соответствует импорту. Дата создания исходника не подтверждена.
[Общие требования серии](../history/acceptance-series.md).

### Текст задания

Исторический текст. Команды, статусы и флажки отражают исходное задание.

~~~~~~~~markdown
# 02. Сохранность evidence и исполняемые wire-контракты

Статус: todo. Приоритет: высокий. Общие правила: [README](README.md). Согласовать assessment/evidence types с 01.

## Проблема в текущем коде

- `evidence.go`, `safeReference`: `URL.Query()` игнорирует parse errors; fragment не проверяется. Ссылки `https://host/trace?token=secret;ignored=x` и `https://host/trace#access_token=secret` проходят и сохраняются. Этот validator используется также для `Grade.EvidenceRefs`.
- `adapters/httpjson/http.go`, `Target.Run`: `target_error` возвращается до записи `out.Events`. Серверный tool event исчезает, а capture способен остаться sealed с полной пустой tool coverage. Transport/decode ошибки также требуют явной семантики неполной доставки.
- `runner.go`, `TargetResult.OutcomeRefs` — неиспользуемое поле; refs не попадают ни в projection, ни в trial record.
- `schemas/http-request-v1.json` требует `trial.seed`, но `Handler` декодирует его в int64 и принимает отсутствие как zero. `DisallowUnknownFields` не проверяет presence. `internal/schemagen` и ручные runtime checks могут расходиться.
- `export.go`, `Export` сводит все ошибки Deliver к `sink_unavailable`, включая identity conflict; host теряет основание для retry policy.

## Результат и контракт

Evidence не становится полной из-за отсутствия доставленных событий. Данные проходят разрешённую policy до retention; wire validity и runtime validity проверяются согласованно.

1. Определить reference contract: различить синтаксическую допустимость URI и host-разрешение на retention. Проверять ошибки `ParseQuery`, userinfo и явно определить fragment policy; неоднозначные/malformed значения отвергать. Для поддерживаемых URL форм закрыть известные credential-bearing случаи. Не обещать обнаружение произвольного секрета в path/query/opaque URI по blacklist. Сохранять возможность безопасных host artifact IDs и URI без навязывания HTTP-only модели всем consumers.
2. Применить одинаковые инварианты к capture, restore и grading refs. Default по-прежнему ничего чувствительного не сохраняет; пользовательская policy и projection отвечают за доменную классификацию. Не копировать секретное значение в reason/log при отказе.
3. В HTTP bridge сначала валидировать envelope/protocol и сохранить разрешённые доступные события/usage, затем вернуть известный `target_error`. Отделить target failure от unsupported version/status/capabilities. Partial side effects нельзя терять из-за отсутствия успешного output.
4. Ввести явную передачу полноты evidence либо эквивалентную проверяемую семантику завершения. При transport/decode/size/timeout errors, когда полнота не доказана, отмечать incomplete. При target_error не считать трассу неполной автоматически, если протокол достоверно подтверждает полноту событий: качество исполнения и полнота записи независимы.
5. Удалить `TargetResult.OutcomeRefs`. Оставить единый путь outcome references через policy-controlled evidence; обновить примеры и docs. Не добавлять второй обходной канал произвольных refs мимо capture и не вводить универсальную доменную outcome-модель.
6. Для всех поддерживаемых wire kinds определить обязательность, nullability, zero values, enum/major versions, limits и additional properties. Общий corpus должен проверять согласованность JSON Schema и runtime decode/restore, включая HTTP request/response. Runtime может иметь дополнительные семантические проверки checksum/state; зафиксировать границу structural schema vs semantic validation.
7. Обеспечить проверку наличия обязательных полей до вызова target. Сохранять явный seed=0 допустимым; отсутствие seed — не то же самое. Не переносить независимый dev validator в core runtime ради удобства.
8. Сохранить классификацию ошибок export: invalid/conflict/unsupported/cancelled/delivery failure в объёме, позволяющем host выбрать retry. Verdict исходного артефакта неизменяем. Не добавлять auto-retry/outbox/transport в core.

## Приёмка

- [ ] Обе указанные credential-ссылки отвергаются до retention, то же поведение у restored evidence и grade refs. Safe opaque IDs/URI, разрешённые контрактом, продолжают работать.
- [ ] HTTP target после одного записанного эффекта возвращает ошибку: доступное событие и usage сохранены, статус target failure не превращается в unsupported.
- [ ] Оборванный/слишком большой/невалидный HTTP ответ не создаёт пустую полную evidence; absence grader не может доказать отсутствие действия по такой записи.
- [ ] Невалидная/неизвестная wire версия не приводит к доверию недостоверным событиям или dispatch серверного target.
- [ ] Запрос без required seed и с null seed отвергается до invoke; явный 0 принимается. Missing/null/zero/unknown/duplicate keys покрыты общим corpus для поддерживаемых wire типов.
- [ ] Независимый `contracttest` проверяет positive и negative cases; schema-generation drift обнаруживается проверкой воспроизводимости генерации без изменения рабочей директории.
- [ ] `OutcomeRefs` и обходные legacy-пути удалены; CRM/outcome example работает через разрешённый evidence pipeline.
- [ ] Export conflict отличим от временной ошибки доставки; повторная доставка не меняет quality verdict.
- [ ] Обновлены design, HTTP protocol, schema versions, conformance, restore tests и примеры.

## Границы

Не строить DLP-сервис, URL reputation engine, streaming transport, OpenTelemetry/Langfuse adapter, storage backend или авторизацию. Для потери событий до доставки честного incomplete достаточно; streaming — отдельное будущее решение при наличии требования. Не ослаблять schema ради принятия текущего ошибочного runtime поведения.
~~~~~~~~
