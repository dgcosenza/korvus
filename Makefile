EXCEPTIONS_DIR := pkg/korvus/exceptions
EXCEPTIONS_FILE_PATTERN := *.json
VERSION ?= 1.0.0
LDFLAGS := -s -w -X github.com/dgcosenza/korvus/pkg/utils.Version=$(VERSION)
GO_PKGS := $(shell find . -name '*.go' -not -path '*/testdata/*' -not -path './vendor/*' -exec dirname {} + | sort -u)

.PHONY: build vet test test-race lint lint-fix vulncheck trivy \
	sort-exception-files validate-exception-sorting \
	dedup-exception-files validate-exception-duplications clean

build:
	@mkdir -p build
	go build -trimpath -ldflags="$(LDFLAGS)" -o build/korvus .

vet:
	go vet $(GO_PKGS)

test:
	go test -race -coverprofile=coverage.txt -shuffle=on -count=1 $(GO_PKGS)

test-race:
	go test -race -shuffle=on -count=1 $(GO_PKGS)

lint:
	golangci-lint run

lint-fix:
	golangci-lint run --fix

vulncheck:
	govulncheck $(GO_PKGS)

trivy:
	trivy fs --scanners vuln,misconfig --severity LOW,MEDIUM,HIGH,CRITICAL --exit-code 1 .

sort-exception-files:
	@echo "Sorting exception files"
	@find $(EXCEPTIONS_DIR) -type f -name '$(EXCEPTIONS_FILE_PATTERN)' -print0 | xargs -0 -n 1 -P 4 sh -c ' \
		jq "with_entries(.value |= sort_by(.Namespace, .ResourceName))" "$$1" > "$$1.tmp" && mv "$$1.tmp" "$$1" \
	' _

validate-exception-sorting:
	@ERR=0; \
	for file in $(wildcard $(EXCEPTIONS_DIR)/*/$(EXCEPTIONS_FILE_PATTERN)); do \
		SORTED=$$(jq "with_entries(.value |= sort_by(.Namespace, .ResourceName))" "$$file"); \
		CURRENT_FILE=$$(jq . "$$file"); \
		if [ "$$CURRENT_FILE" != "$$SORTED" ]; then \
			if [ "$$ERR" = 0 ]; then \
				echo "The following JSON files are not sorted:"; \
				ERR=1; \
			fi; \
			printf "\t%s\n" "$$file"; \
		fi; \
	done; \
	if [ "$$ERR" = 1 ]; then \
		echo "Run the following command to sort all files: make sort-exception-files"; \
		exit 1; \
	fi

dedup-exception-files:
	@echo "Deduplicating exception files"
	@find $(EXCEPTIONS_DIR) -type f -name '$(EXCEPTIONS_FILE_PATTERN)' -print0 | xargs -0 -n 1 -P 4 sh -c ' \
		jq '\''keys[0] as $$key | { ($$key): (.[$$key] | group_by(.Namespace, .ResourceName) | map(.[0])) }'\'' "$$1" > "$$1.tmp" && mv "$$1.tmp" "$$1" \
	' _

validate-exception-duplications:
	@ERR=0; \
	for file in $(wildcard $(EXCEPTIONS_DIR)/*/$(EXCEPTIONS_FILE_PATTERN)); do \
		DUPLICATES=$$(jq 'keys[0] as $$key | .[$$key] | group_by(.Namespace, .ResourceName) | map(select(length > 1))' "$$file"); \
		if [ "$$DUPLICATES" != "[]" ]; then \
			if [ "$$ERR" = 0 ]; then \
				echo "The following JSON files contain duplications:"; \
				ERR=1; \
			fi; \
			printf "\t%s\n" "$$file"; \
		fi; \
	done; \
	if [ "$$ERR" = 1 ]; then \
		echo "Run the following command to deduplicate all files: make dedup-exception-files"; \
		exit 1; \
	fi

clean:
	rm -rf build dist coverage.txt
