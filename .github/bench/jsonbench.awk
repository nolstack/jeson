# jsonbench summary: names are Benchmark/<data>/<kind>/<library>/<op>-N.
# Prints the median ns/op of jeson and every library's ratio to it (above 1 =
# jeson faster), then wins, ties and losses per library at a 3% threshold.
/^Benchmark\// && $3+0 > 0 && $4 == "ns/op" {
	k = $1
	sub(/-[0-9]+$/, "", k)
	n = split(k, p, "/")
	if (n != 5) next
	base = p[2] "/" p[3] "/" p[5]
	lib = p[4]
	key = base SUBSEP lib
	cnt[key]++
	val[key, cnt[key]] = $3
	if (!(base in seen)) { seen[base] = 1; ord[++c] = base }
}
function median(key,   m, a, b, t, s) {
	m = cnt[key]
	for (a = 1; a <= m; a++) s[a] = val[key, a]
	for (a = 1; a <= m; a++) for (b = a + 1; b <= m; b++) if (s[b] < s[a]) { t = s[a]; s[a] = s[b]; s[b] = t }
	return s[int((m + 1) / 2)]
}
END {
	nl = split("JSONv1 JSONv2 JSONIterator SegmentJSON GoJSON SonicJSON SonicStd SonnetJSON", L, " ")
	printf "%-38s %11s", "data/kind/op", "jeson ns"
	for (i = 1; i <= nl; i++) printf " %9s", substr(L[i], 1, 9)
	printf "\n"
	for (i = 1; i <= c; i++) {
		b = ord[i]
		if (!((b SUBSEP "Jeson") in cnt)) continue
		j = median(b SUBSEP "Jeson")
		printf "%-38s %11.0f", b, j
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
	printf "\n%-14s %6s %6s %6s %6s %9s\n", "vs", "pairs", "win", "tie", "lose", "geomean"
	for (x = 1; x <= nl; x++) if (tot[x] > 0)
		printf "%-14s %6d %6d %6d %6d %8.2fx\n", L[x], tot[x], w[x], t[x], l[x], exp(lg[x] / tot[x])
}
