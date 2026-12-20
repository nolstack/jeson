# Multi-library summary: for every benchmark with a Jeson run, the median
# ns/op of each library and its ratio to jeson (above 1 = jeson faster).
/^Benchmark/ && $3+0 > 0 && $4 == "ns/op" {
	k = $1
	sub(/-[0-9]+$/, "", k)
	sub(/^Benchmark_?/, "", k)
	sub_ = ""
	if (index(k, "/") > 0) { sub_ = substr(k, index(k, "/")); k = substr(k, 1, index(k, "/") - 1) }
	n = split(k, parts, "_")
	lib = parts[n]
	base = parts[1]
	for (i = 2; i < n; i++) base = base "_" parts[i]
	base = base sub_
	key = base SUBSEP lib
	cnt[key]++
	val[key, cnt[key]] = $3
	libs[lib] = 1
	if (!(base in seen)) { seen[base] = 1; ord[++c] = base }
}
function median(key,   m, a, b, t, s) {
	m = cnt[key]
	for (a = 1; a <= m; a++) s[a] = val[key, a]
	for (a = 1; a <= m; a++) for (b = a + 1; b <= m; b++) if (s[b] < s[a]) { t = s[a]; s[a] = s[b]; s[b] = t }
	return s[int((m + 1) / 2)]
}
END {
	nl = split("EncodingJson GoJson SonicStd Sonic JsonIter SegmentioJson GoJsonV2", L, " ")
	printf "%-44s %10s", "benchmark", "jeson ns"
	for (i = 1; i <= nl; i++) printf " %9s", substr(L[i], 1, 9)
	printf "\n"
	for (i = 1; i <= c; i++) {
		b = ord[i]
		if (!((b SUBSEP "Jeson") in cnt)) continue
		j = median(b SUBSEP "Jeson")
		printf "%-44s %10.0f", substr(b, 1, 44), j
		for (x = 1; x <= nl; x++) {
			key = b SUBSEP L[x]
			if (!(key in cnt)) { printf " %9s", "-"; continue }
			r = median(key) / j
			printf " %8.2fx", r
			tot[x]++
			lg[x] += log(r)
			if (r >= 1.03) w[x]++; else if (r <= 0.97) l[x]++; else t[x]++
		}
		printf "\n"
	}
	printf "\n%-16s %6s %6s %6s %6s %9s\n", "vs", "pairs", "win", "tie", "lose", "geomean"
	for (x = 1; x <= nl; x++) if (tot[x] > 0)
		printf "%-16s %6d %6d %6d %6d %8.2fx\n", L[x], tot[x], w[x], t[x], l[x], exp(lg[x] / tot[x])
}
