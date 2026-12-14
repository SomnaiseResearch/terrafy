# Working on Terra

Use Go 1.26 and a trusted Terraform installation. Run these checks from the repository root.

```sh
gofmt -w cmd internal
go mod verify
go vet ./...
go test -race ./...
go build -trimpath -o terra ./cmd/terra
python3 scripts/acceptance.py ./terra
```

The acceptance script runs in temporary directories. Add `--scanners` to require all eight scanners and test their handling of an insecure AWS example. Add `--model` to exercise a configured tool-calling model on real creation and migration tasks. Model calls may incur charges. The live check enables validation and sends synthetic files to the configured endpoint. Run it in an isolated trusted environment.

## Provider integration test

```sh
export TERRA_TEST_RANDOM_ROOT="$PWD/internal/tf/testdata/random"
terraform -chdir="$TERRA_TEST_RANDOM_ROOT" init -backend=false -input=false -lockfile=readonly
go test -count=1 -run TestLiveProvider ./internal/tf
```

This checks release-matched documentation, the schema, a generated resource, a successful validation and an unsupported argument diagnosed by Terraform. It needs network access. No cloud account is used.

## Changes worth testing

* A new provider rule needs secure, insecure and unresolved inputs. Use only synthetic examples.
* A scanner needs a projected report, a malformed-report test, a status for absent binaries and an integration run. Never forward a scanner's full report to a model.
* An editor change should prove the patch applies, leaves user changes alone and preserves meaningful addresses. Add a migration fixture for refactors.
* A model integration should prove tools execute in the intended order, errors reach the model and a text-only answer cannot count as a successful edit.
* Run the acceptance suite with the same model, starting root and request budget when comparing changes. Report failures as well as successes.

## Portable build

The Apple Silicon assembly recipe requires Python 3.11+, uv, Go and the reviewed Homebrew binaries listed in `packaging/bundle.py`. It checks input binary digests, downloads the pinned supplemental tools and policies, resolves the pinned Python dependencies, embeds a manifest checksum and runs an integrity and validation check. The released directory is relocatable. Development builds use PATH. Review each third-party update before adjusting its pin.

```sh
python3 packaging/bundle.py --out ./dist
```

Do not commit generated archives, model weights, provider caches or plan files. Keep third-party licenses and provenance through packaging. A release to the public requires a separate license decision and review of redistribution terms, signing, supported platforms and disclosure channels.
