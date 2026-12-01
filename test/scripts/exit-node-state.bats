#!/usr/bin/env bats
# Tests for apps/exit-node/state-sync.sh. No network: redis-cli, age and age-keygen are the stubs in
# exit-node-state/bin. They keep "Redis" in files under $TESTTMP/redis/ and "encrypt" with a reversible transform
# tagged with the recipient. STATE_POLL_SECONDS=1 and BOOT_WAIT_SECONDS=2 keep the waits short (the boot default is
# 60). A real-age round trip runs only if age and age-keygen are installed. Ported from
# scripts/test/exit-node-state/run_tests.sh (ADR 0004).

setup_file() {
  # before the stubs shadow them
  REAL_AGE="$(command -v age || true)"
  REAL_KEYGEN="$(command -v age-keygen || true)"
  export REAL_AGE REAL_KEYGEN
}

setup() {
  load ../helpers
  sync="$REPO/apps/exit-node/state-sync.sh"
  stubs="$REPO/test/scripts/exit-node-state/bin"
  tmp="$BATS_TEST_TMPDIR"
  export TESTTMP="$tmp"
  unset REDISCLI_AUTH
  export PATH="$stubs:$PATH"
  export REDIS_URL=redis://default:pw@redis.example:6379 STATE_AGE_IDENTITY=SECRET-A
  export STATE_REDIS_KEY=app:state STATE_POLL_SECONDS=1 BOOT_WAIT_SECONDS=2
  state="$tmp/state/tailscaled.state"
  export STATE_FILE="$state"
  rkey="$tmp/redis/app_state"
  setlog="$tmp/redis/set.log"
  doc='{"Profile":"x","_current-profile":"y"}'
  bgpids=""
  mkdir -p "$tmp/state" "$tmp/redis"
}

teardown() {
  for p in $bgpids; do kill "$p" 2> /dev/null || true; done
}

# put an "encrypted" value into the fake Redis, as identity $1 would have produced it
seed_redis() { printf '%s' "$2" | age -r "pub-$1" -a > "$rkey"; }
nsets() { if [ -f "$setlog" ]; then wc -l < "$setlog" | tr -d ' '; else echo 0; fi; }
nfiles() { find "$tmp/state" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' '; }
files() { (cd "$tmp/state" && ls | tr '\n' ' '); }
# wait (max 20 s) until the background watch has printed "watching" into file $1
await_watch() {
  local i=0
  while ! grep -q "state-sync: watching" "$1" 2> /dev/null && [ "$i" -lt 40 ]; do sleep 0.5; i=$((i + 1)); done
}
# wait (max 15 s) until set.log has at least $1 lines
await_sets() {
  local i=0
  while [ "$(nsets)" -lt "$1" ] && [ "$i" -lt 30 ]; do sleep 0.5; i=$((i + 1)); done
}
# watch OUT [env...]: starts the watcher in the background (fd 3 closed so bats does not wait for it)
watch() {
  local out=$1
  shift
  env "$@" "$sync" watch > "$out" 2>&1 3>&- &
  wpid=$!
  bgpids="$bgpids $wpid"
}
# stop the watcher; its exit status (143 after TERM) is not the test's
stop() {
  kill "$wpid" 2> /dev/null || true
  wait "$wpid" 2> /dev/null || true
}

# --- restore

@test "restore: key present -> STATE_FILE replaced with decrypted content" {
  seed_redis SECRET-A "$doc"
  echo old > "$state"
  run "$sync" restore
  assert_success
  [ "$(cat "$state")" = "$doc" ]
}

@test "restore: key missing + file present -> Redis seeded, file untouched" {
  echo local-state > "$state"
  run "$sync" restore
  assert_success
  [ "$(nsets)" = 1 ]
  [ "$(cat "$state")" = local-state ]
  [ -f "$rkey" ]
}

@test "restore: key missing + no file -> exit 0, no file created" {
  run "$sync" restore
  assert_success
  [ ! -e "$state" ]
  [ "$(nsets)" = 0 ]
}

@test "restore: redis down + file present -> exit 0, file untouched, falls back" {
  echo local-state > "$state"
  touch "$tmp/redis_down"
  run "$sync" restore
  assert_success
  assert_output --partial "falling back"
  [ "$(cat "$state")" = local-state ]
}

@test "restore: redis down + no file -> exit 1, no file" {
  touch "$tmp/redis_down"
  run "$sync" restore
  assert_failure 1
  [ ! -e "$state" ]
}

@test "restore: wrong identity -> exit 1, file byte-identical" {
  seed_redis SECRET-B "$doc"
  echo local-state > "$state"
  before="$(cksum < "$state")"
  run "$sync" restore
  assert_failure 1
  [ "$(cksum < "$state")" = "$before" ]
  [ "$(nfiles)" = 1 ]
}

@test "restore: malformed EXISTS reply (rc 0) -> exit 1, no seed, file untouched" {
  echo local-state > "$state"
  before="$(cksum < "$state")"
  echo "ERR something odd" > "$tmp/exists_reply"
  run "$sync" restore
  assert_failure 1
  [ "$(nsets)" = 0 ]
  [ "$(cksum < "$state")" = "$before" ]
}

@test "restore: PING error text (rc 0) + file -> not ready, falls back" {
  echo local-state > "$state"
  echo "NOAUTH Authentication required." > "$tmp/ping_reply"
  run "$sync" restore
  assert_success
  assert_output --partial "falling back"
  [ "$(nsets)" = 0 ]
}

@test "restore: PING error text (rc 0) + no file -> exit 1" {
  echo "NOAUTH Authentication required." > "$tmp/ping_reply"
  run "$sync" restore
  assert_failure 1
  [ ! -e "$state" ]
}

@test "restore: seed push fails + file present -> exit 0, file untouched, error logged" {
  echo local-state > "$state"
  run env AGE_FAIL_ENCRYPT=1 "$sync" restore
  assert_success
  assert_output --partial "seeding Redis failed"
  [ "$(cat "$state")" = local-state ]
}

@test "restore: Redis value decrypts to nothing -> exit 1, file untouched, no scratch left" {
  seed_redis SECRET-A ""
  echo local-state > "$state"
  before="$(cksum < "$state")"
  run "$sync" restore
  assert_failure 1
  assert_output --partial "decrypted state is empty"
  [ "$(cksum < "$state")" = "$before" ]
  [ "$(nfiles)" = 1 ]
}

@test "restore: stale scratch files removed, other files next to the state file kept" {
  seed_redis SECRET-A "$doc"
  : > "$state.sync.AbC123"
  : > "$state.sync.AbC123.enc"
  echo keep > "$state.backup"
  run "$sync" restore
  assert_success
  [ "$(files)" = "tailscaled.state tailscaled.state.backup " ]
}

@test "the boot wait is wall-clock (3 s calls, BOOT_WAIT_SECONDS=2 -> gives up within 5 s)" {
  touch "$tmp/redis_down" "$tmp/redis_slow"
  t0="$(date +%s)"
  run "$sync" restore
  t1="$(date +%s)"
  assert_failure 1
  [ $((t1 - t0)) -le 5 ]
}

# --- push and watch

@test "push: empty or missing file -> no SET" {
  run "$sync" push
  assert_success
  : > "$state"
  run "$sync" push
  assert_success
  [ "$(nsets)" = 0 ]
}

@test "watch: unchanged file over 3 s -> one push; changed file -> two" {
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  echo v1 > "$state"
  await_sets 1
  n1="$(nsets)"
  sleep 3
  n2="$(nsets)"
  echo v2 > "$state"
  await_sets 2
  n3="$(nsets)"
  stop
  [ "$n1" = 1 ] && [ "$n2" = 1 ] && [ "$n3" = 2 ]
  grep -q "state-sync: pushed" "$tmp/watch.out"
}

@test "watch: file present at start -> pushed once, no repeat while unchanged, once more on change" {
  echo v1 > "$state"
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  await_sets 1
  n1="$(nsets)"
  sleep 3
  n2="$(nsets)"
  echo v2 > "$state"
  await_sets 2
  n3="$(nsets)"
  stop
  [ "$n1" = 1 ] && [ "$n2" = 1 ] && [ "$n3" = 2 ]
}

@test "watch: no state file -> no push" {
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  sleep 3
  n="$(nsets)"
  stop
  [ "$n" = 0 ]
}

@test "watch: failed push is retried on a later cycle" {
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  touch "$tmp/redis_down"
  echo v1 > "$state"
  sleep 3
  a="$(nsets)"
  rm -f "$tmp/redis_down"
  await_sets 1
  b="$(nsets)"
  stop
  [ "$a" = 0 ] && [ "$b" = 1 ]
}

@test "watch: no scratch files while idle or after a push (only the state file)" {
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  none="$(nfiles)"
  echo v1 > "$state"
  await_sets 1
  sleep 0.5
  after="$(files)"
  stop
  [ "$none" = 0 ]
  [ "$after" = "tailscaled.state " ]
}

@test "watch: TERM during a long poll exits at once (143) and leaves no sleep behind" {
  poll=$((2000 + $$ % 1000)) # unique, so pgrep below cannot match another run's sleep
  watch "$tmp/watch.out" STATE_POLL_SECONDS=$poll
  await_watch "$tmp/watch.out"
  sleep 1
  t0="$(date +%s)"
  kill -TERM "$wpid"
  wrc=0
  wait "$wpid" 2> /dev/null || wrc=$?
  t1="$(date +%s)"
  sleep 0.5
  stray=0
  if pgrep -f "sleep $poll" > /dev/null 2>&1; then stray=1; fi
  [ "$wrc" = 143 ]
  [ $((t1 - t0)) -le 2 ]
  [ "$stray" = 0 ]
}

# --- configuration

@test "REDIS_URL unset: restore/watch/push exit 0 and run no redis-cli" {
  echo x > "$state"
  for sub in restore push; do
    run env -u REDIS_URL "$sync" "$sub"
    assert_success
  done
  watch /dev/null -u REDIS_URL
  sleep 2
  alive=0
  if kill -0 "$wpid" 2> /dev/null; then alive=1; fi
  stop
  run env -u REDIS_URL REDIS_URL= "$sync" restore
  assert_success
  [ "$alive" = 0 ]
  [ ! -e "$tmp/redis_calls.log" ]
}

@test "bad subcommand -> exit 64" {
  run "$sync" bogus
  assert_failure 64
  run "$sync"
  assert_failure 64
  run env -u REDIS_URL "$sync" bogus
  assert_failure 64
}

@test "REDIS_URL set but no STATE_AGE_IDENTITY -> exit 1" {
  echo x > "$state"
  run env -u STATE_AGE_IDENTITY "$sync" restore
  assert_failure 1
}

@test "real age: push then restore round trip (value encrypted in Redis)" {
  if [ -z "$REAL_AGE" ] || [ -z "$REAL_KEYGEN" ]; then
    skip "age/age-keygen not installed"
  fi
  real="$tmp/real"
  mkdir -p "$real/bin"
  ln -s "$REAL_AGE" "$real/bin/age"
  ln -s "$REAL_KEYGEN" "$real/bin/age-keygen"
  cp "$stubs/redis-cli" "$real/bin/redis-cli"
  ident="$("$REAL_KEYGEN" 2> /dev/null | grep '^AGE-SECRET-KEY-')"
  printf '%s\n' "$doc" > "$state"
  run env PATH="$real/bin:/usr/bin:/bin" STATE_AGE_IDENTITY="$ident" "$sync" push
  assert_success
  rm -f "$state"
  run env PATH="$real/bin:/usr/bin:/bin" STATE_AGE_IDENTITY="$ident" "$sync" restore
  assert_success
  [ "$(cat "$state")" = "$doc" ]
  ! grep -q "$doc" "$rkey"
}

@test "redis calls run under timeout 5 by default; REDIS_TIMEOUT_SECONDS overrides it" {
  mkdir -p "$tmp/tbin"
  printf '#!/usr/bin/env bash\necho "$1 $2" >> "$TESTTMP/timeout.log"\nshift; exec "$@"\n' > "$tmp/tbin/timeout"
  chmod +x "$tmp/tbin/timeout"
  echo local-state > "$state"
  run env PATH="$tmp/tbin:$PATH" "$sync" restore
  assert_success
  [ -s "$tmp/timeout.log" ]
  [ "$(sort -u "$tmp/timeout.log")" = "5 redis-cli" ]
  rm -f "$tmp/timeout.log"
  run env REDIS_TIMEOUT_SECONDS=3 PATH="$tmp/tbin:$PATH" "$sync" restore
  [ "$(sort -u "$tmp/timeout.log")" = "3 redis-cli" ]
}

# --- credentials: the password reaches redis-cli only as REDISCLI_AUTH (decoded), never in its arguments

# check_url URL PASSWORD USER BARE_URL: restore (seeded) and push with URL; PASSWORD is the expected decoded password,
# USER the expected --user (empty = none), BARE_URL the -u argument.
check_url() {
  seed_redis SECRET-A "$doc"
  echo old > "$state"
  REDIS_URL="$1" "$sync" restore > "$tmp/o.txt" 2>&1 || return 1
  REDIS_URL="$1" "$sync" push >> "$tmp/o.txt" 2>&1 || return 1
  calls="$(cat "$tmp/redis_calls.log")"
  [ "$(cat "$state")" = "$doc" ] || return 1
  [ "$(sort -u "$tmp/redis_auth.log")" = "$2" ] || return 1
  [ "$(wc -l < "$tmp/redis_auth.log" | tr -d ' ')" = "$(wc -l < "$tmp/redis_calls.log" | tr -d ' ')" ] || return 1
  # nothing secret (raw or percent-encoded form) in any argument
  case "$calls" in *"$2"* | *%[0-9A-F][0-9A-F]*) [ -z "$2" ] || return 1 ;; esac
  if [ -n "$3" ]; then
    echo "$calls" | grep -qF -- "--user $3 " || return 1
  else
    ! echo "$calls" | grep -q -- "--user" || return 1
  fi
  echo "$calls" | grep -qF -- "-u ${4} "
}

@test "redis url: percent-encoded password -> REDISCLI_AUTH decoded, user via --user, no secret in arguments" {
  check_url 'redis://default:p%40ss%3Aw%2Frd%2541@redis.example:6379/1' 'p@ss:w/rd%41' default \
    'redis://redis.example:6379/1'
}

@test "redis url: '@', ':', quotes, backslash and TLS scheme/IPv6 host survive the split" {
  check_url 'rediss://u1:a@b@c:d%7Ee%60%24%22%27%5C@[::1]:6380' 'a@b@c:d~e`$"'"'"'\' u1 'rediss://[::1]:6380'
}

@test "redis url: empty user -> no --user" {
  check_url 'redis://:onlypw@redis.example:6379' 'onlypw' '' 'redis://redis.example:6379'
}

@test "redis url: userinfo without ':' is the password (as redis-cli reads it)" {
  check_url 'redis://pw%25@redis.example:6379' 'pw%' '' 'redis://redis.example:6379'
}

@test "redis url: a '%' not followed by two hex digits is kept literally" {
  check_url 'redis://u:50%zz%41@redis.example:6379' '50%zzA' u 'redis://redis.example:6379'
}

@test "redis url: no credentials -> URL untouched, REDISCLI_AUTH not set" {
  check_url 'redis://redis.example:6379' '<unset>' '' 'redis://redis.example:6379'
}

# --- the identity file: mode 600 while it exists, gone after every exit path

@test "identity file: mode 600 when written, removed after push and after restore" {
  echo local-state > "$state"
  "$sync" push > /dev/null 2>&1
  "$sync" restore > /dev/null 2>&1
  ip="$(sed -n 1p "$tmp/idfile_path.log")"
  [ "$(sort -u "$tmp/idfile_mode.log")" = "-rw-------" ]
  [ "$(wc -l < "$tmp/idfile_path.log" | tr -d ' ')" = 2 ]
  [ -n "$ip" ]
  [ ! -e "$ip" ]
  [ ! -e "$(sed -n 2p "$tmp/idfile_path.log")" ]
}

@test "identity file: removed after a failed restore" {
  seed_redis SECRET-B "$doc"
  echo local-state > "$state"
  run "$sync" restore
  [ "$(wc -l < "$tmp/idfile_path.log" | tr -d ' ')" = 1 ]
  [ ! -e "$(cat "$tmp/idfile_path.log")" ]
}

@test "identity file: present with mode 600 while watching, removed on TERM (exit 143)" {
  watch "$tmp/watch.out"
  await_watch "$tmp/watch.out"
  ip="$(cat "$tmp/idfile_path.log")"
  mode_live="$(ls -l "$ip" | cut -c1-10)"
  present=no
  [ ! -e "$ip" ] || present=yes
  kill -TERM "$wpid"
  wrc=0
  wait "$wpid" 2> /dev/null || wrc=$?
  [ "$present" = yes ]
  [ "$mode_live" = "-rw-------" ]
  [ "$wrc" = 143 ]
  [ ! -e "$ip" ]
}

@test "no output line (stdout or stderr) contains the identity, the password or state content" {
  seed_redis SECRET-A "$doc"
  echo local-state > "$state"
  export REDIS_URL=redis://default:Hunter2pw@redis.example:6379
  {
    "$sync" restore
    "$sync" push
    seed_redis SECRET-B "$doc"
    "$sync" restore
    touch "$tmp/redis_down"
    "$sync" push
    "$sync" restore
    rm -f "$tmp/redis_down"
    env -u STATE_AGE_IDENTITY "$sync" restore
  } > "$tmp/all.out" 2>&1 || true
  [ -s "$tmp/all.out" ]
  for secret in SECRET-A SECRET-B Hunter2pw '"Profile"' local-state; do
    if grep -qF -- "$secret" "$tmp/all.out"; then
      echo "leaked: $secret"
      return 1
    fi
  done
}
