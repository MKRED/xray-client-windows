#!/usr/bin/env bash
# Кладёт исходники зависимостей в vendor/ и накладывает на Xray-core наши правки из patches/xray-core.
# Go сам собирает из vendor/, если он есть. Без этого шага сборка падает: клиент ссылается на tun.FakeFilter,
# которого нет в чистом Xray-core.
# Если правка не ложится (после обновления Xray файл изменился), скрипт падает: её надо перенести руками.
set -euo pipefail
cd "$(dirname "$0")/.."

rm -rf vendor
go mod vendor
xray=vendor/github.com/xtls/xray-core
for p in patches/xray-core/*.patch; do
  echo "patch: $p"
  if ! git apply --directory="$xray" --whitespace=nowarn "$p"; then
    echo "::error::правка $p не ложится на Xray-core из go.mod — перенесите её на новую версию" >&2
    exit 1
  fi
done
