###############################################################################
###                                  Proto                                  ###
###############################################################################

proto-help:
	@echo "proto subcommands"
	@echo ""
	@echo "Usage:"
	@echo "  make proto-[command]"
	@echo ""
	@echo "Available Commands:"
	@echo "  all        Run proto-format and proto-gen"
	@echo "  format     Format Protobuf files"
	@echo "  gen        Generate Protobuf files"

proto: proto-help
proto-all: proto-format proto-gen

###############################################################################
###                                Protobuf                                 ###
###############################################################################

protoVer=0.15.2
protoImageName=ghcr.io/cosmos/proto-builder:$(protoVer)
protoImage=$(DOCKER) run --rm -v $(CURDIR):/workspace --workdir /workspace $(protoImageName)

proto-all: proto-format proto-lint proto-gen

proto-gen:
	@echo "Generating Protobuf files"
	@$(protoImage) sh ./scripts/protocgen.sh

proto-swagger-gen:
	@echo "Generating Protobuf Swagger"
	@$(protoImage) sh ./scripts/protoc-swagger-gen.sh

proto-format:
	@$(protoImage) find ./ -name "*.proto" -exec clang-format -i {} \;

proto-lint:
	@$(protoImage) buf lint --error-format=json

proto-check-breaking:
	@$(protoImage) buf breaking --against $(HTTPS_GIT)#branch=main

SWAGGER_DIR=./swagger-proto
THIRD_PARTY_DIR=$(SWAGGER_DIR)/third_party

# copy_proto copies module $(1)'s $(2) directory into third_party/$(3), and
# fails if the module doesn't have it. The module cache is read-only, so each
# copy is made writable for the next one.
define copy_proto
	@echo "Copying $(1) $(2)..."
	@DIR=$$(go list -m -f '{{.Dir}}' $(1)); \
	if [ -d "$$DIR/$(2)" ]; then \
		mkdir -p "$(THIRD_PARTY_DIR)/$(3)"; \
		cp -r "$$DIR/$(2)"/* "$(THIRD_PARTY_DIR)/$(3)"; \
		chmod -R 755 "$(THIRD_PARTY_DIR)"; \
	else \
		echo "ERROR: $(1) has no $(2)" >&2; exit 1; \
	fi
endef

proto-download-deps:
	@echo "Downloading dependencies..."
	@go mod download
	@rm -rf "$(THIRD_PARTY_DIR)"
	@mkdir -p "$(THIRD_PARTY_DIR)"

	$(call copy_proto,github.com/cosmos/cosmos-sdk,proto,)
	@# circuit, crisis and nft protos sit under contrib/ without the cosmos/ prefix
	$(call copy_proto,github.com/cosmos/cosmos-sdk,contrib/proto,cosmos)
	$(call copy_proto,github.com/cosmos/interchain-security/v7,proto,)
	$(call copy_proto,github.com/cosmos/evm,proto/cosmos,cosmos)
	$(call copy_proto,github.com/CosmWasm/wasmd,proto,)
	$(call copy_proto,github.com/cosmos/ibc-go/v11,proto,)

	@# Remove buf.yaml and buf.lock from third_party to avoid module conflicts.
	@# We do not want to use buf.yaml from either cosmos-sdk or connect because
	@# third_party is a merged directory of multiple modules.
	@find "$(THIRD_PARTY_DIR)" -name "buf.yaml" -delete
	@find "$(THIRD_PARTY_DIR)" -name "buf.lock" -delete

	mkdir -p "$(THIRD_PARTY_DIR)/cosmos_proto" && \
	curl -SSL https://raw.githubusercontent.com/cosmos/cosmos-proto/main/proto/cosmos_proto/cosmos.proto > "$(THIRD_PARTY_DIR)/cosmos_proto/cosmos.proto"

	mkdir -p "$(THIRD_PARTY_DIR)/gogoproto" && \
	curl -SSL https://raw.githubusercontent.com/cosmos/gogoproto/main/gogoproto/gogo.proto > "$(THIRD_PARTY_DIR)/gogoproto/gogo.proto"

	mkdir -p "$(THIRD_PARTY_DIR)/google/api" && \
	curl -sSL https://raw.githubusercontent.com/googleapis/googleapis/master/google/api/annotations.proto > "$(THIRD_PARTY_DIR)/google/api/annotations.proto"
	curl -sSL https://raw.githubusercontent.com/googleapis/googleapis/master/google/api/http.proto > "$(THIRD_PARTY_DIR)/google/api/http.proto"

	mkdir -p "$(THIRD_PARTY_DIR)/cosmos/ics23/v1" && \
	curl -sSL https://raw.githubusercontent.com/cosmos/ics23/master/proto/cosmos/ics23/v1/proofs.proto > "$(THIRD_PARTY_DIR)/cosmos/ics23/v1/proofs.proto"

docs:
	@echo
	@echo "=========== Generate Message ============"
	@echo
	@make proto-download-deps
	./scripts/generate-docs.sh

	@if [ -n "$$(git status --porcelain -- client/docs)" ]; then \
        echo "\033[91mSwagger docs are out of sync!!!\033[0m";\
        exit 1;\
    else \
        echo "\033[92mSwagger docs are in sync\033[0m";\
    fi
	@echo
	@echo "=========== Generate Complete ============"
	@echo
.PHONY: docs