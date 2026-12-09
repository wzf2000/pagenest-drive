#!/bin/bash
set -euo pipefail

VERSION="${1:-1.0.0}"
VERSION="${VERSION#v}"
export NODE_OPTIONS="${NODE_OPTIONS:---max-old-space-size=8192}"

cd assets
rm -rf build
yarn install --frozen-lockfile --network-timeout 1000000
npm_package_name=pagenest-drive-frontend npm_package_version="${VERSION}" yarn run build

cd ..
rm -f application/statics/assets.zip
zip -r - assets/build > application/statics/assets.zip
