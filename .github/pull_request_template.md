## Summary

<!-- What changed and why, in a few sentences. -->

Closes #

## How it was verified

<!-- Show the new test failing before the change, for the reason you expected,
     then passing with it. A test that passes before the change proves nothing. -->

## Checklist

- [ ] Test written first and seen failing, before the code that makes it pass
- [ ] A bug fix starts with a test that reproduces the bug
- [ ] `make check` passes locally
- [ ] Clean code rules in [CLAUDE.md](../CLAUDE.md) hold: short single-purpose functions, no dead or commented-out code, no ignored errors
- [ ] No new dependency, or its license is compatible with GPL-3.0
- [ ] Nothing environment-specific (hostnames, addresses, credentials) is committed
- [ ] Docs updated if behaviour, configuration or CI changed

<!-- Required to merge: lint, validate (Go), Security Summary.
     See docs/CI.md for what each job does. -->
