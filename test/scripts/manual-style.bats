#!/usr/bin/env bats
# Tests for scripts/check-manual-style.py, the check of docs/writing-manuals.md. Ported from
# scripts/test/manual-style/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  check="$REPO/scripts/check-manual-style.py"
  md="$BATS_TEST_TMPDIR/a.md"
  long=$(words 30)
  twenty_one=$(words 21)
}

words() { printf 'word %.0s' $(seq 1 "$1") | sed 's/ $//'; }

# style TEXT: the check on a manual that holds TEXT (printf %b, so \n is a new line)
style() {
  printf '%b\n' "$1" > "$md"
  "$check" "$md"
}

# refused TEXT EXPECTED: the check fails and names EXPECTED
refused() {
  run style "$1"
  assert_failure
  assert_output --partial "$2"
}

@test "short text passes" {
  run style 'Stop the node. The node stops.'
  assert_success
}

@test "a description over 25 words fails; 21 words pass" {
  refused "$long." '30 words, limit 25'
  run style "$twenty_one."
  assert_success
}

@test "an instruction over 20 words fails; a bullet uses the description limit" {
  refused "1. $twenty_one." '21 words, limit 20'
  run style "- $twenty_one."
  assert_success
}

@test "a paragraph of 7 sentences fails; 6 pass, and list items are not one paragraph" {
  refused 'One. Two. Three. Four. Five. Six. Seven.' '7 sentences'
  run style 'One. Two. Three. Four. Five. Six.'
  assert_success
  run style '- One. Two. Three.\n- Four. Five. Six.\n- Seven.'
  assert_success
}

@test "contractions, words to replace and abbreviations fail" {
  refused "It does not work and we cannot use what won't start." 'contraction'
  refused 'Ensure that it runs.' 'make sure'
  refused 'It goes via the proxy.' 'through'
  refused 'Use a value, e.g. this one.' 'for example'
}

@test "code, code blocks, tables, headings and comments are left out" {
  for text in "Run \`$long\` now." "\`\`\`\n$long.\n\`\`\`" "| $long. |" "# $long." "<!-- $long. -->"; do
    run style "$text"
    assert_success
  done
}

@test "a link counts as its text, code may hold a banned word, a hyphenated word is one word" {
  run style 'See [the guide](https://example.com/a/b/c/d/e/f/g/h) now.'
  assert_success
  # shellcheck disable=SC2016 # literal backticks, the check reads them
  run style 'Set `ensure` to true.'
  assert_success
  run style 'This is a via-point.'
  assert_success
}

@test "wrapped lines are one paragraph" {
  refused "$twenty_one\nmore words here and here and here." 'limit 25'
}
