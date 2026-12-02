# Xray Client для Windows

Личный VPN-клиент для Windows на Go с ядром [Xray-core](https://github.com/XTLS/Xray-core),
встроенным как библиотека. Родственник Android-клиента
[MKRED/xray-client](https://github.com/MKRED/xray-client): та же логика, свой интерфейс на Wails.

Главное требование: смена сервера, обновление подписки и смена списка программ
не пересоздают TUN и не рвут открытые соединения.

## Как устроено

- Все серверы сразу загружены в ядро как исходящие `srv-N`. Трафик идёт через балансировщик
  `proxy`; смена сервера — это смена его цели (`SetOverrideTarget`). Уже открытые соединения
  остаются на прежнем сервере.
- Подписка обновляется добавлением и удалением исходящих на ходу (`AddOutboundHandler`,
  `RemoveHandler`); удаление не закрывает соединения, открытые через сервер.
- Раздельное туннелирование — правила маршрутизации по имени процесса (`process`), которые
  заменяются на ходу (`RemoveRule` / `AddRule`).
- Режим «Маршруты»: у каждой группы программ свой балансировщик `r-<id>` со своими блоками
  серверов. Новый маршрут добавляет балансировщик в работающее ядро вместе с правилами
  (`AddRule`), сервер маршрута — цель его балансировщика, а если рабочих нет — `block` или
  `direct`. Программы — правило `process` (имя, путь или папка). Старые режимы получают
  прежний конфиг, это проверяет `internal/xconf/testdata/old_modes.json`.
- TUN — встроенный `tun`-вход Xray с Wintun, маршрут `0.0.0.0/0` в TUN, собственные соединения
  ядра привязаны к основному интерфейсу (`autoOutboundsInterface`).

```
cmd/xray-proto/     консольный прототип 0.0
internal/links/     разбор vless/vmess/trojan/ss и подписок (перенос LinkParser.kt)
internal/xconf/     сборка JSON-конфига Xray (перенос XrayConfig.kt)
internal/engine/    запущенное ядро и изменения на ходу
internal/logx/      лог с ротацией и маскировкой секретов
```

## Сборка

Нужен Go 1.27 (его требует Xray-core 26.11.9).

```
go test ./...
GOOS=windows GOARCH=amd64 go build -o xray-proto.exe ./cmd/xray-proto
```

CI (`.github/workflows/build.yml`) собирает `xray-proto.exe` под Windows, кладёт рядом
`wintun.dll` и выкладывает zip как артефакт сборки. Пре-релиз: Actions → build → Run workflow с тегом вида `v0.0.1` (или пуш такого тега).

Как тестировать прототип — [docs/PROTOTYPE.md](docs/PROTOTYPE.md).
