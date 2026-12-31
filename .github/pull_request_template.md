## What and why

One change per PR. Link the issue if there is one.

## How I checked it

- [ ] `make check` passes (vet, golangci-lint, race tests)
- [ ] Gated suites run, if this touches index, characterize, validate or bench, and which ones:
- [ ] No test or make target calls a paid API
- [ ] If a number in the README changed, the file it comes from changed too
