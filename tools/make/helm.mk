# This is a wrapper to manage helm chart
#
# All make targets related to helms are defined in this file.

include tools/make/env.mk

CHARTS := $(wildcard charts/*)

IMAGE_PULL_POLICY ?= IfNotPresent
OCI_REGISTRY ?= oci://docker.io/envoyproxy
CHART_NAME ?= gateway-helm
CHART_VERSION ?= ${RELEASE_VERSION}

.PHONY: helm-test.grafana-operator
helm-test.grafana-operator: ## Test dashboard imports with Grafana Operator in a disposable kind cluster.
	@mkdir -p $(OUTPUT_DIR)
	@$(GO_TOOL) kind create cluster --name eg-grafana-operator --kubeconfig $(OUTPUT_DIR)/grafana-operator.kubeconfig
	@trap '$(GO_TOOL) kind delete cluster --name eg-grafana-operator' EXIT; \
		KUBECONFIG=$(OUTPUT_DIR)/grafana-operator.kubeconfig bash tools/hack/test-grafana-operator.sh

##@ Helm
.PHONY: helm-package
helm-package: ## Package envoy gateway relevant helm charts.
helm-package:
	@for chart in $(CHARTS); do \
    	$(LOG_TARGET); \
      	$(MAKE) $(addprefix helm-package., $$(basename $${chart})); \
	done

.PHONY: helm-package.%
helm-package.%: helm-generate.%
	$(eval COMMAND := $(word 1,$(subst ., ,$*)))
	$(eval CHART_NAME := $(COMMAND))
	$(GO_TOOL) helm package charts/${CHART_NAME} --app-version ${TAG} --version ${CHART_VERSION} --destination ${OUTPUT_DIR}/charts/

.PHONY: helm-push
helm-push: ## Push envoy gateway relevant helm charts to OCI registry.
helm-push:
	@for chart in $(CHARTS); do \
		$(LOG_TARGET); \
		$(MAKE) $(addprefix helm-push., $$(basename $${chart})); \
	done

.PHONY: helm-push.%
helm-push.%: helm-package.%
	$(eval COMMAND := $(word 1,$(subst ., ,$*)))
	$(eval CHART_NAME := $(COMMAND))
	$(GO_TOOL) helm push ${OUTPUT_DIR}/charts/${CHART_NAME}-${CHART_VERSION}.tgz ${OCI_REGISTRY}

.PHONY: helm-generate
helm-generate:
	@for chart in $(CHARTS); do \
  		$(LOG_TARGET); \
  		$(MAKE) $(addprefix helm-generate., $$(basename $${chart})); \
  	done

.PHONY: helm-generate.%
helm-generate.%:
	$(eval COMMAND := $(word 1,$(subst ., ,$*)))
	$(eval CHART_NAME := $(COMMAND))
	@if test -f "charts/${CHART_NAME}/values.tmpl.yaml"; then \
  		GatewayImage=${IMAGE}:${TAG} GatewayImagePullPolicy=${IMAGE_PULL_POLICY} EnvoyProxyImage=${ENVOY_PROXY_IMAGE} \
  		envsubst < charts/${CHART_NAME}/values.tmpl.yaml > ./charts/${CHART_NAME}/values.yaml; \
  	fi
	@for i in 1 2 3; do \
		$(GO_TOOL) helm dependency update charts/${CHART_NAME} && break; \
		if [ $$i -eq 3 ]; then exit 1; fi; \
		echo "helm dependency update failed, retrying in 5s"; sleep 5; \
	done
	$(GO_TOOL) helm lint charts/${CHART_NAME} || exit 1

	# The jb does not support self-assigned jsonnetfile, so entering working dir before executing jb.
	@if [ ${CHART_NAME} == "gateway-addons-helm" ]; then \
  		$(call log, "Run jsonnet generate for dashboards in chart: ${CHART_NAME}!"); \
  		workDir="charts/${CHART_NAME}/dashboards"; \
  		pushd $$workDir; $(GO_TOOL) jb install; popd; \
  		for file in $$(find $${workDir} -maxdepth 1 -name '*.libsonnet'); do \
  		    name=$$(basename $$file .libsonnet); \
  		    $(GO_TOOL) jsonnet -J $${workDir}/vendor $${workDir}/$${name}.libsonnet > $${workDir}/$${name}.gen.json; \
  		done \
  	fi

.PHONY: helm-template
helm-template: ## Render helm chart templates with test values.
	@for chart in $(CHARTS); do \
  		$(LOG_TARGET); \
  		$(MAKE) $(addprefix helm-template., $$(basename $${chart})); \
  	done

.PHONY: helm-template.%
helm-template.%: ## Render helm chart templates with test values.
	$(eval COMMAND := $(word 1,$(subst ., ,$*)))
	$(eval CHART_NAME := $(COMMAND))
	$(call log, "Run helm template for chart: ${CHART_NAME}!");
	@for file in $(wildcard test/helm/${CHART_NAME}/*.in.yaml); do \
  		filename=$$(basename $${file}); \
  		output="$${filename%.in.*}.out.yaml"; \
        if [ ${CHART_NAME} == "gateway-addons-helm" ]; then \
			$(GO_TOOL) helm template ${CHART_NAME} charts/${CHART_NAME} -f $${file} > test/helm/${CHART_NAME}/$$output --namespace=monitoring || exit 1; \
        elif [ ${CHART_NAME} == "gateway-crds-helm" ]; then \
			$(GO_TOOL) helm template ${CHART_NAME} charts/${CHART_NAME} -f $${file} > test/helm/${CHART_NAME}/$$output || exit 1; \
        else \
			$(GO_TOOL) helm template ${CHART_NAME} charts/${CHART_NAME} -f $${file} > test/helm/${CHART_NAME}/$$output --namespace=envoy-gateway-system || exit 1; \
  	  	fi; \
	done
