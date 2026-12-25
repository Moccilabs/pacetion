#!/bin/sh
# Checks, tests and builds the web app without the paid code in src/ee/, in a copy (AD-7).
set -eu
cd "$(dirname "$0")/.."
web=$PWD
copy=$(mktemp -d)
trap 'rm -rf "$copy"' EXIT
trap 'exit 130' INT TERM

mkdir "$copy/web"
tar -cf - --exclude=./node_modules --exclude=./dist --exclude=./src/ee . | tar -xf - -C "$copy/web"
ln -s "$web/node_modules" "$copy/web/node_modules"
ln -s "$(dirname "$web")/packages" "$copy/packages"
cd "$copy/web"
[ ! -e src/ee ]
npm run typecheck
npm run test
npm run build
