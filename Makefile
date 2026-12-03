CLUSTER = lightning-playground

# Load the Docker images into the kind cluster
load-images:
	@VERSION=$$(cat version.txt); \
	IMAGES=" \
		LMare/lightning-playground-api:$$VERSION \
		LMare/lightning-playground-sidecar-api:$$VERSION \
		LMare/lightning-playground-sidecar-btcd:$$VERSION \
		LMare/lightning-playground-sidecar-lnd:$$VERSION \
		btcsuite/btcd:v0.25.0"; \
	for img in $$IMAGES; do \
		kind load docker-image $$img --name $(CLUSTER); \
	done
	@# NATS and LND are pulled, not built. "kind load docker-image" fails on a pulled multi-platform
	@# image with the containerd image store, so only the host platform is saved and loaded as an archive.
	@for img in \
		nats:$$(sed -n 's/^NATS_TAG=//p' .env) \
		axllent/mailpit:$$(sed -n 's/^MAILPIT_TAG=//p' .env) \
		lightninglabs/lnd:$$(sed -n 's/^LND_TAG=//p' .env); do \
		ARCHIVE=$$(mktemp); \
		{ docker image inspect $$img >/dev/null 2>&1 || docker pull $$img; } && \
		docker save --platform linux/$$(docker version --format '{{.Server.Arch}}') -o $$ARCHIVE $$img && \
		kind load image-archive $$ARCHIVE --name $(CLUSTER); \
		STATUS=$$?; rm -f $$ARCHIVE; [ $$STATUS -eq 0 ] || exit $$STATUS; \
	done

create-cluster:
	@if kind get clusters | grep -q $(CLUSTER); then \
		echo "Cluster '$(CLUSTER)' already exists. Skipping creation."; \
	else \
		kind create cluster --name $(CLUSTER) --config kubernetes/cluster/cluster.yaml; \
		echo "cluster created"; \
	fi

delete-cluster:
	kind delete cluster --name $(CLUSTER)

deploy: apply-manifests ensure-lnd-nodes

apply-manifests:
	kubectl apply -f kubernetes/manifests/namespace.yaml
	while [ "$$(kubectl get ns lightning-playground -o jsonpath='{.status.phase}')" != "Active" ]; do sleep 1; done
	kubectl apply -R -f kubernetes/manifests
	kubectl config set-context --current --namespace=lightning-playground

# The lnd StatefulSet has no "replicas" in its manifest, so a deploy does not set the count. This
# target brings it to max(LND_MIN_NODES, current replicas, highest lnd-data-lnd-N volume + 1) and
# never lowers it: the nodes added from the app, and the ones of a scale to 0, come back.
LND_MIN_NODES ?= 4
ensure-lnd-nodes:
	@NS=lightning-playground; \
	CURRENT=$$(kubectl get sts lnd -n $$NS -o jsonpath='{.spec.replicas}') || exit 1; \
	CURRENT=$${CURRENT:-0}; \
	TARGET=$$(kubectl get pvc -n $$NS -o name | sed -n 's|.*/lnd-data-lnd-\([0-9][0-9]*\)$$|\1|p' \
		| awk -v min=$(LND_MIN_NODES) -v cur=$$CURRENT 'BEGIN{t=(min>cur)?min:cur} {if ($$1+1>t) t=$$1+1} END{print t}'); \
	if [ "$$TARGET" -gt "$$CURRENT" ]; then \
		echo "Scaling lnd from $$CURRENT to $$TARGET nodes"; \
		kubectl scale sts lnd -n $$NS --replicas=$$TARGET; \
	else \
		echo "lnd keeps its $$CURRENT nodes"; \
	fi


bake-all:
	docker buildx bake

bake-app:
	docker buildx bake api sidecars


# This target adds an entry to the /etc/hosts file to map lightning-playground.local
add-in-hosts:
	@app="127.0.0.1	lightning-playground.local"; \
	grafana="127.0.0.1	grafana.lightning-playground.local"; \
	if ! grep -q "$$app" /etc/hosts; then \
		echo "Adding '$$app' to /etc/hosts..."; \
		echo "$$app" | sudo tee -a /etc/hosts; \
		echo "done"; \
	fi; \
	if ! grep -q "$$grafana" /etc/hosts; then \
		echo "Adding '$$grafana' to /etc/hosts..."; \
		echo "$$grafana" | sudo tee -a /etc/hosts; \
		echo "done"; \
	fi

all: bake-all create-cluster load-images deploy-postgres deploy add-in-hosts create-monitoring-cluster
refresh-new-version: bump-version bake-app load-images deploy

check-deps:
	@command -v docker >/dev/null 2>&1 || { echo "docker is missing"; exit 1; } && \
	command -v kind   >/dev/null 2>&1 || { echo "kind is missing"; exit 1; } && \
	command -v kubectl >/dev/null 2>&1 || { echo "kubectl is missing"; exit 1; } && \
	docker buildx version >/dev/null 2>&1 || { echo "docker buildx is missing"; exit 1; } && \
	helm version >/dev/null 2>&1 || { echo "helm is missing"; exit 1; } && \
	echo "All dependencies are installed."
	@# only a warning: see "raise the inotify limits" in the README
	@if [ -r /proc/sys/fs/inotify/max_user_instances ] && [ "$$(cat /proc/sys/fs/inotify/max_user_instances)" -lt 512 ]; then \
		echo "WARNING: fs.inotify.max_user_instances is $$(cat /proc/sys/fs/inotify/max_user_instances) (below 512): lnd sidecars can wait in retry. See the README."; \
	fi

# Increment the version number in all relevant files or set it to a specific value if provided
bump-version:
	@old=$$(cat version.txt); \
	if [ -n "$(VERSION)" ]; then \
		new="$(VERSION)"; \
	else \
		new=$$(echo $$old | awk -F- '{print $$1 "-" $$2+1}'); \
	fi; \
	echo "Ancienne version: $$old"; \
	echo "Nouvelle version: $$new"; \
	echo $$new > version.txt; \
	find . -type f \( -name "*.yaml" -o -name "*.yml" -o -name "*.env" -o -name "docker-bake.*" \) \
		-exec sed -i "s/$$old/$$new/g" {} + && \
	echo "Version updated in all files."


deploy-monitoring-stack:
	helm dependency update kubernetes/helm/monitoring
	helm upgrade --install monitoring kubernetes/helm/monitoring -n monitoring

deploy-postgres:
	helm repo add bitnami https://charts.bitnami.com/bitnami
	helm repo update
	helm install postgres bitnami/postgresql -n lightning-playground \
		--set auth.postgresPassword=superpassword \
		--set auth.username=appuser \
		--set auth.password=apppassword \
		--set auth.database=appdb



.PHONY: load-images create-cluster delete-cluster deploy apply-manifests ensure-lnd-nodes add-in-hosts all check-deps bake-all bake-app bump-version refresh-new-version deploy-monitoring-stack deploy-postgres
