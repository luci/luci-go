#!/bin/bash
# Copyright 2026 The LUCI Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

die() {
  printf '%s\n' "$@" 1>&2
  exit 1
}

cd -- "$(dirname "$0")" || die 'cannot chdir'
[ -f gen_ts_proto.sh ] || die 'failed to find own directory'

# Go to the root of the src directory
cd ../../../../../..
[ -d ./go.chromium.org ] || die 'no chromium.org directory'
[ -d ./infra ] || die 'no infra directory'
[ -d ./go.chromium.org/luci/common/proto/googleapis ] || die 'no googleapis protos'

# Generate into a temporary directory first so ts-proto's transitive imports
# (e.g. google/protobuf/*.pb.ts) do not overwrite shared bindings owned by
# milo/ui/scripts/gen_proto.sh with exportCommonSymbols=false.
TMP_OUT=$(mktemp -d) || die 'failed to create temp output directory'
TMP_OUT=$(cd "${TMP_OUT}" && pwd) || die 'failed to resolve temp output directory'

# Setup symlink hack for go.chromium.org/infra
cleanup() {
  unlink ./go.chromium.org/infra 1>/dev/null 2>/dev/null
  if [[ -n "${TMP_OUT}" ]]; then
    rm -rf "${TMP_OUT}"
  fi
}
trap cleanup EXIT
unlink ./go.chromium.org/infra 1>/dev/null 2>/dev/null
ln -s ../infra ./go.chromium.org/infra || die 'failed to make infra symlink'

# Generate TS bindings
protoc \
  --plugin=./go.chromium.org/luci/milo/ui/node_modules/.bin/protoc-gen-ts_proto \
  \
  -I=./go.chromium.org/luci/common/proto/googleapis \
  -I=./go.chromium.org/chromiumos/config/proto \
  -I=./ \
  \
  --ts_proto_out="${TMP_OUT}" \
  \
  --ts_proto_opt=fileSuffix=.pb \
  --ts_proto_opt=useExactTypes=false \
  --ts_proto_opt=removeEnumPrefix=false \
  --ts_proto_opt=forceLong=string,esModuleInterop=true \
  --ts_proto_opt=unrecognizedEnum=false \
  --ts_proto_opt=useDate=string,useReadonlyTypes=true \
  --ts_proto_opt=exportCommonSymbols=false \
  \
  ./go.chromium.org/infra/fleetconsole/api/fleetconsolerpc/service.proto || die 'Failed to generate fleetconsole TS protos.'

PROTO_ROOT="./go.chromium.org/luci/milo/ui/src/proto"
FLEET_REL="go.chromium.org/infra/fleetconsole"
[ -d "${TMP_OUT}/${FLEET_REL}" ] || die "expected generated directory ${FLEET_REL} not found"

# Fail loudly if Fleet Console introduces a new shared proto dependency that
# does not yet exist in src/proto, rather than overwriting shared files or
# leaving broken imports behind.
MISSING_SHARED=()
while IFS= read -r -d '' generated_file; do
  rel_path="${generated_file#"${TMP_OUT}/"}"
  if [[ ! -f "${PROTO_ROOT}/${rel_path}" ]]; then
    MISSING_SHARED+=("${rel_path}")
  fi
done < <(find "${TMP_OUT}" -name "*.pb.ts" -type f ! -path "${TMP_OUT}/${FLEET_REL}/*" -print0)

if [[ "${#MISSING_SHARED[@]}" -gt 0 ]]; then
  printf 'Missing shared proto binding(s) in %s:\n' "${PROTO_ROOT}" >&2
  printf '  %s\n' "${MISSING_SHARED[@]}" >&2
  die 'Regenerate shared protos via milo/ui/scripts/gen_proto.sh first.'
fi

# Replace only generated Fleet Console bindings; preserve hand-maintained files
# such as api/fleetconsolerpc/index.ts and OWNERS.
mkdir -p "${PROTO_ROOT}/${FLEET_REL}" || die 'Failed to create fleetconsole proto directory.'
find "${PROTO_ROOT}/${FLEET_REL}" -name "*.pb.ts" -type f -delete || die 'Failed to clear old fleetconsole TS protos.'
cp -R "${TMP_OUT}/${FLEET_REL}/." "${PROTO_ROOT}/${FLEET_REL}/" || die 'Failed to copy generated fleetconsole TS protos.'
find "${PROTO_ROOT}/${FLEET_REL}" -mindepth 1 -type d -empty -delete

echo "Successfully generated fleetconsole TS protos."
