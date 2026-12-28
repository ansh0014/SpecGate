# SpecGate Repository Guardrails
# Format: RULE_TYPE[CRITICAL|WARNING]: pattern

FORBID_PATTERN[CRITICAL]: (TODO|FIXME|REPLACE_WITH_)
FORBID_CONFIG[CRITICAL]: (password|secret|api_key)\s*=\s*[^$\s]+
REQUIRE_TEST[WARNING]: **/*_test.go

# Acceptance Criteria
AC: All changed modules pass deterministic SpecGate verification
