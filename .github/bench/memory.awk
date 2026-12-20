# Per case: median allocs/op and B/op per library; per library vs jeson:
# cases with fewer/equal/more allocs, geomean ratio (lib+1)/(jeson+1) for
# allocs and bytes. mode=jb: Benchmark/<d>/<k>/<lib>/<op>; mode=gc: Benchmark_<case>_<Lib>.
function med(arr, key, n,   a, b, t, s) {
	for (a = 1; a <= n; a++) s[a] = arr[key, a]
	for (a = 1; a <= n; a++) for (b = a + 1; b <= n; b++) if (s[b] < s[a]) { t = s[a]; s[a] = s[b]; s[b] = t }
	return s[int((n + 1) / 2)]
}
/^Benchmark/ {
	al = ""; by = ""
	for (f = 2; f <= NF; f++) { if ($f == "allocs/op") al = $(f-1); if ($f == "B/op") by = $(f-1) }
	if (al == "") next
	k = $1; sub(/-[0-9]+$/, "", k)
	if (mode == "jb") { np = split(k, p, "/"); if (np != 5) next; base = p[2] "/" p[3] "/" p[5]; lib = p[4] }
	else { lib = k; sub(/.*_/, "", lib); base = k; sub(/_[^_]*$/, "", base) }
	key = base SUBSEP lib; c[key]++; A[key, c[key]] = al; B[key, c[key]] = by
	bases[base] = 1; libs[lib] = 1
}
END {
	for (b in bases) {
		jk = b SUBSEP "Jeson"; if (!(jk in c)) continue
		ja = med(A, jk, c[jk]); jb = med(B, jk, c[jk])
		for (l in libs) {
			if (l == "Jeson") continue
			lk = b SUBSEP l; if (!(lk in c)) continue
			la = med(A, lk, c[lk]); lb = med(B, lk, c[lk])
			n[l]++
			if (la > ja) w[l]++; else if (la == ja) t[l]++; else { lo[l]++; if (show) printf "  more allocs: %s vs %s jeson=%d %s=%d\n", b, l, ja, l, la }
			ga[l] += log((la + 1) / (ja + 1)); gb[l] += log((lb + 1) / (jb + 1))
		}
	}
	printf "%-14s %5s %6s %6s %6s %10s %10s\n", "vs", "cases", "fewer", "equal", "more", "allocs x", "bytes x"
	for (l in n) printf "%-14s %5d %6d %6d %6d %9.2fx %9.2fx\n", l, n[l], w[l], t[l], lo[l], exp(ga[l]/n[l]), exp(gb[l]/n[l])
}
