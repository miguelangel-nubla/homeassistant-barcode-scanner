docs-build:
	docker run --rm -it -p 8000:8000 -v ${PWD}:/docs squidfunk/mkdocs-material build --strict

docs-serve:
	docker run --rm -it -p 8000:8000 -v ${PWD}:/docs squidfunk/mkdocs-material

# Needs protoc and protoc-gen-go (go install google.golang.org/protobuf/cmd/protoc-gen-go@latest)
proto:
	protoc --go_out=. --go_opt=paths=source_relative pkg/esphome/pb/api.proto

test:
	go test -race -timeout 60s ./...

# Home Assistant's ESPHome client against the bridge. Needs Python.
e2e:
	python3 -m venv dist/e2e-venv
	dist/e2e-venv/bin/pip install -q -r tests/e2e/requirements.txt
	dist/e2e-venv/bin/python tests/e2e/test_bridge.py
