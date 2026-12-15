## Summary

<!-- What problem does this solve, and why is this the smallest useful change? Link the issue. -->

## Behavior and compatibility

<!-- Observable behavior, command line, configuration or policy changes, migrations, rollback. Write "None" where it applies. -->

## Validation

<!-- Exact commands and results. Explain any check you did not run. -->

## Security

<!--
Effects on permissions, protected paths, the shell sandbox, the terraform guard, what runs on the user's machine and
what is sent to model providers or other services. Write "None" where it applies.
-->

## Evaluation

<!-- For changes to the agent's behavior: the tasks you ran with `terrafy eval --only`, the summary and the Tool errors section. Remove this section otherwise. -->

## Checklist

- [ ] Commits are signed off (`git commit -s`) and follow Conventional Commits.
- [ ] `gofmt -l cmd internal scripts` prints nothing; `go vet ./...` and `go test -race ./...` pass.
- [ ] Documentation and `CHANGELOG.md` are updated where behavior changed.
- [ ] User-facing text contains no en or em dashes.
- [ ] I posted the CLA sentence from `CLA.md` as a comment on this pull request.
