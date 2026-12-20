#!/usr/bin/env bash
# Runs one of the two third-party benchmark suites with jeson entered as a
# participant, against the jeson source tree this script belongs to.
#
#   run.sh jsonbench <outdir> [count]
#   run.sh goccy     <outdir> [count]
#
# BENCH, if set, narrows the benchmarks run (a -bench pattern), for a quick
# check. Results are written to <outdir>/<suite>.txt, with the machine and Go
# version at the top.
set -euo pipefail

suite=${1:?suite: jsonbench or goccy}
out=$(mkdir -p "${2:?output directory}" && cd "$2" && pwd)
count=${3:-3}
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The suites at the commits jeson was measured against.
jsonbench_commit=6ccc987
goccy_commit=476d0bb

enter_jeson() {
	go mod edit -require=github.com/nolstack/jeson@v0.0.0 -replace=github.com/nolstack/jeson="$root"
}

{
	echo "# suite: $suite"
	echo "# jeson: $(git -C "$root" describe --tags --always --dirty 2>/dev/null || echo unknown)"
	echo "# go: $(go version)"
	echo "# cpu: $(grep -m1 'model name' /proc/cpuinfo 2>/dev/null | cut -d: -f2- | sed 's/^ //' || sysctl -n machdep.cpu.brand_string 2>/dev/null || uname -m)"
	echo "# cores: $(getconf _NPROCESSORS_ONLN)"
} >"$out/$suite.txt"

case $suite in
jsonbench)
	git clone -q https://github.com/go-json-experiment/jsonbench "$work/jsonbench"
	cd "$work/jsonbench"
	git checkout -q "$jsonbench_commit"
	git apply "$here/jsonbench.patch"
	enter_jeson
	go get github.com/bytedance/sonic@v1.16.0 github.com/goccy/go-json@v0.12.0
	go mod tidy
	go test -run '^$' -bench "${BENCH:-^Benchmark\$}" -benchtime 1s -count "$count" -timeout 240m . | tee -a "$out/$suite.txt"
	;;
goccy)
	git clone -q https://github.com/goccy/go-json "$work/go-json"
	cd "$work/go-json"
	git checkout -q "$goccy_commit"
	cp "$here"/goccy/*.go benchmarks/
	cd benchmarks
	enter_jeson
	go mod tidy
	go test -run '^$' \
		-bench "${BENCH:-_(EncodingJson|GoJson|Jeson|Sonic|SonicStd|JsonIter|SegmentioJson|GoJsonV2)\$}" \
		-skip 'Jsontext|UnmarshalPath|UnorderedMap|NoHTMLEscape|LikeSonic' \
		-benchtime 1s -count "$count" -timeout 240m . | tee -a "$out/$suite.txt"
	;;
*)
	echo "unknown suite: $suite" >&2
	exit 2
	;;
esac
