#!/bin/sh
# Checks, tests and builds the web app without the paid code in src/ee/, in a copy (AD-7).
set -eu
cd "$(dirname "$0")/.."
web=$PWD
copy=$(mktemp -d)
trap 'rm -rf "$copy"' EXIT
trap 'exit 130' INT TERM

tar -cf - --exclude=./node_modules --exclude=./dist --exclude=./src/ee . | tar -xf - -C "$copy"
ln -s "$web/node_modules" "$copy/node_modules"
cd "$copy"
[ ! -e src/ee ]
npm run typecheck
npm run test
npm run build
