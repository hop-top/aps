#!/usr/bin/env bash
# Tests for scripts/12fcc-grade.sh with a stub `kit` on PATH-independent
# KIT_BIN. Hermetic: temp dirs only, no network, no real kit. Covers the
# stale-verdict hazard: committed verdict files must never be read as
# the result of a grade that failed in this run.
#
# Usage:
#   ./scripts/test-12fcc-grade.sh

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/12fcc-grade.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Stub kit. `conformance grade <dir> ... -o <file>` behaves per
# $STUB_GRADE_<scenario-id with - as _>: fail-silent (exit 1, no file),
# pass, fail (writes a fail verdict, exit 1 like a gate), ungradable.
cat > "$work/kit" <<'STUB'
#!/usr/bin/env bash
case "$*" in
  "conformance svc serve --help") exit 0 ;;
  "conformance svc token mint"*)
    printf 'Token (copy now, shown once):\n  stub-token\n'; exit 0 ;;
  "conformance svc serve"*)
    echo '{"port": 4242}'; while :; do sleep 1; done ;;
  "conformance grade"*)
    dir="$3"; sid="$(basename "$dir")"; out=""
    prev=""; for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
    var="STUB_GRADE_${sid//-/_}"; mode="${!var:-pass}"
    case "$mode" in
      fail-silent) echo "boom" >&2; exit 1 ;;
      pass) v=pass; rc=0 ;;
      fail) v=fail; rc=1 ;;
      ungradable) v=ungradable; rc=0 ;;
    esac
    printf '{"scenario_id":"%s","verdict":"%s","facets":[{"factor":3,"status":"%s"}]}\n' \
      "$sid" "$v" "$v" > "$out"
    exit "$rc" ;;
esac
exit 0
STUB
chmod +x "$work/kit"

fails=0
ok()  { echo "ok: $1"; }
bad() { echo "FAIL: $1" >&2; fails=$((fails + 1)); }

# new_conf: fresh conformance dir with cassettes a, b and stale PASS
# verdicts for both (as committed in the repo).
new_conf() {
  conf="$work/conf.$RANDOM"
  mkdir -p "$conf/cassettes/a" "$conf/cassettes/b" "$conf/verdicts"
  for s in a b; do
    echo "scenario_id: $s" > "$conf/cassettes/$s/manifest.yaml"
    echo '{"scenario_id":"'"$s"'","verdict":"pass","facets":[{"factor":3,"status":"pass"}],"stale":true}' \
      > "$conf/verdicts/$s.json"
  done
}

# run [VAR=val ...]: sets rc and out.
run() {
  set +e
  out="$(env APS_12FCC_CONF="$conf" KIT_BIN="$work/kit" "$@" bash "$SCRIPT" 2>&1)"
  rc=$?
  set -e
}

# 1. grade fails and writes nothing; stale pass must not surface.
new_conf
run STUB_GRADE_a=fail-silent
[ "$rc" -eq 1 ] && ok "failed grade exits 1" || bad "failed grade exit $rc, want 1"
case "$out" in *"MEASUREMENT FAILURE"*) ok "reports measurement failure" ;; *) bad "no MEASUREMENT FAILURE: $out" ;; esac
# Neither the per-scenario line nor the rollup table may show a verdict for a.
blk="$(printf '%s\n' "$out" | awk '/^==> grading a /{f=1;next} /^==> /{f=0} f')"
case "$blk" in *"verdict:"*) bad "verdict printed for failed scenario a" ;; *) ok "no verdict printed for failed scenario" ;; esac
printf '%s\n' "$out" | grep -E '^  a +[a-z]' >/dev/null && bad "failed scenario a in rollup table" || ok "failed scenario absent from rollup"
if [ -e "$conf/verdicts/a.json" ] && grep -q stale "$conf/verdicts/a.json"; then
  bad "stale verdict a.json left in place"
else
  ok "stale verdict removed"
fi
grep -q stale "$conf/verdicts/b.json" && bad "b.json not refreshed" || ok "graded scenario refreshed"

# 2. happy path.
new_conf
run
[ "$rc" -eq 0 ] && ok "happy path exits 0" || bad "happy path exit $rc: $out"
case "$out" in *"MEASUREMENT FAILURE"*) bad "happy path reported failure" ;; *) ok "happy path clean" ;; esac
grep -q stale "$conf/verdicts/a.json" && bad "a.json not refreshed" || ok "verdict file refreshed"

# 3. fail verdict (kit gates with non-zero): measurement fine, rc by STRICT.
new_conf
run STUB_GRADE_a=fail
[ "$rc" -eq 0 ] && ok "fail verdict exits 0 without STRICT" || bad "fail verdict exit $rc: $out"
grep -q '"verdict":"fail"' "$conf/verdicts/a.json" && ok "fail verdict kept" || bad "fail verdict not stored"
new_conf
run STUB_GRADE_a=fail STRICT=1
[ "$rc" -eq 2 ] && ok "STRICT fail verdict exits 2" || bad "STRICT exit $rc, want 2"

# 4. ungradable verdict is a measurement failure.
new_conf
run STUB_GRADE_b=ungradable
[ "$rc" -eq 1 ] && ok "ungradable exits 1" || bad "ungradable exit $rc, want 1"

# 5. STRICT with a failed grade still reports measurement failure (1, not 0).
new_conf
run STUB_GRADE_a=fail-silent STRICT=1
[ "$rc" -eq 1 ] && ok "STRICT + failed grade exits 1" || bad "STRICT + failed grade exit $rc, want 1"

if [ "$fails" -ne 0 ]; then
  exit 1
fi
echo "all passed"
