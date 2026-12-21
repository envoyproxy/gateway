tools.bindir = tools/bin
tools.srcdir = tools/src

# Shell scripts
# =============
#
tools/sync-docs-codeowners = $(tools.bindir)/sync-docs-codeowners
$(tools.bindir)/%: $(tools.srcdir)/%.sh
	mkdir -p $(@D)
	install $< $@

# `pip install`-able things
# =========================
#
tools/codespell    = $(tools.bindir)/codespell
tools/yamllint     = $(tools.bindir)/yamllint
tools/release-notes-docs = $(tools.bindir)/release-notes-docs
$(tools.bindir)/%.d/venv: $(tools.srcdir)/%/requirements.txt
	mkdir -p $(@D)
	python3 -m venv $@
	$@/bin/pip3 install --trusted-host pypi.org --trusted-host files.pythonhosted.org --disable-pip-version-check -r $< || (rm -rf $@; exit 1)
$(tools.bindir)/%: $(tools.bindir)/%.d/venv	
	@if [ -e $(tools.srcdir)/$*/$*.sh ]; then \
		ln -sf ../../$(tools.srcdir)/$*/$*.sh $@; \
	else \
		ln -sf $*.d/venv/bin/$* $@; \
	fi

# kube-api-linter
# ===============
#
tools/kube-api-linter = $(tools.bindir)/kube-api-linter
$(tools/kube-api-linter):
	cd $(CURDIR)/tools && \
	go build -buildmode=plugin -o bin/kube-api-linter.so sigs.k8s.io/kube-api-linter/pkg/plugin

ifneq ($(GOOS),windows)
# Shellcheck
# ==========
#
tools/shellcheck = $(tools.bindir)/shellcheck
SHELLCHECK_VERSION=0.8.0
SHELLCHECK_ARCH=$(shell uname -m)
# shellcheck uses the same binary on Intel and Apple Silicon Mac.
ifeq ($(GOOS),darwin)
SHELLCHECK_ARCH=x86_64
endif
SHELLCHECK_TXZ = https://github.com/koalaman/shellcheck/releases/download/v$(SHELLCHECK_VERSION)/shellcheck-v$(SHELLCHECK_VERSION).$(GOOS).$(SHELLCHECK_ARCH).tar.xz
tools/bin/$(notdir $(SHELLCHECK_TXZ)):
	mkdir -p $(@D)
	curl -sSfL $(CURL_RETRY) $(SHELLCHECK_TXZ) -o $@
%/bin/shellcheck: %/bin/$(notdir $(SHELLCHECK_TXZ))
	mkdir -p $(@D)
	tar -C $(@D) -Jxmf $< --strip-components=1 shellcheck-v$(SHELLCHECK_VERSION)/shellcheck

# Dart Sass
# =========
#
# Hugo v0.170.0 removed LibSass, so the docs site needs the Dart Sass binary on
# PATH to compile the Docsy SCSS. Keep DART_SASS_VERSION in sync with netlify.toml.
DART_SASS_VERSION ?= 1.109.0
DART_SASS_OS = $(subst darwin,macos,$(shell uname -s | tr '[:upper:]' '[:lower:]'))
DART_SASS_ARCH = $(subst aarch64,arm64,$(subst x86_64,x64,$(shell uname -m)))
DART_SASS_TGZ = https://github.com/sass/dart-sass/releases/download/$(DART_SASS_VERSION)/dart-sass-$(DART_SASS_VERSION)-$(DART_SASS_OS)-$(DART_SASS_ARCH).tar.gz
tools.dart-sass.dir = $(tools.bindir)/dart-sass-$(DART_SASS_VERSION)
tools/dart-sass = $(tools.dart-sass.dir)/sass
$(tools/dart-sass):
	mkdir -p $(@D)
	curl -sSfL $(CURL_RETRY) $(DART_SASS_TGZ) | tar -C $(@D) -xzmf - --strip-components=1
endif

# npm-based tools
# ================
#
tools/markdownlint = tools/node_modules/.bin/markdownlint
tools/linkinator = tools/node_modules/.bin/linkinator
tools/node_modules/.bin/%: tools/package-lock.json tools/package.json
	cd tools && npm ci

tools.clean: # Remove all tools
	@$(LOG_TARGET)
	rm -rf $(tools.bindir)
	rm -rf tools/node_modules

.PHONY: clean
clean: ## Remove all files that are created during builds.
clean: tools.clean

.PHONY: reclaim-storage
reclaim-storage: ## Removes unnecessary packages and artifacts from GitHub Actions Runner
	bash ./tools/hack/reclaim-storage.sh
