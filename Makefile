CLUSTER = lightning-playground

# Local port used to reach the Prefect server of the cluster through a temporary port-forward
PREFECT_PORT ?= 4200
PREFECT_LOCAL_API = http://127.0.0.1:$(PREFECT_PORT)/api

# Shell prelude: wait for the Prefect server, open a port-forward, wait until the API answers,
# and close the port-forward when the recipe ends (success, failure or Ctrl-C).
# It must be in the same shell line as the commands that need the API.
PREFECT_PORT_FORWARD = \
	if curl -s --max-time 2 -o /dev/null $(PREFECT_LOCAL_API)/health; then \
		echo "port $(PREFECT_PORT) is already in use: stop what listens on it or set PREFECT_PORT"; exit 1; \
	fi; \
	kubectl rollout status deployment/prefect-server -n data --timeout=300s || exit 1; \
	kubectl port-forward svc/prefect-server $(PREFECT_PORT):4200 -n data >/dev/null & PF_PID=$$!; \
	trap 'kill $$PF_PID 2>/dev/null' EXIT; trap 'exit 130' INT TERM; \
	TRIES=0; \
	until curl -sf --max-time 2 -o /dev/null $(PREFECT_LOCAL_API)/health; do \
		TRIES=$$((TRIES+1)); \
		if [ $$TRIES -ge 60 ] || ! kill -0 $$PF_PID 2>/dev/null; then \
			echo "Prefect API not reachable on $(PREFECT_LOCAL_API)"; exit 1; \
		fi; \
		sleep 1; \
	done

# Prefect CLI taken from the flow image: same Prefect version, deps and code as the flow runs
PREFECT_CLI = docker run --rm --network host --pull never -e PREFECT_API_URL=$(PREFECT_LOCAL_API)

# Load the Docker images into the kind cluster
load-images:
	@VERSION=$$(cat version.txt); \
	IMAGES=" \
		LMare/lightning-playground-api:$$VERSION \
		LMare/lightning-playground-sidecar-api:$$VERSION \
		LMare/lightning-playground-sidecar-btcd:$$VERSION \
		LMare/lightning-playground-sidecar-lnd:$$VERSION \
		LMare/duckdb-elt-service:$$VERSION \
		LMare/prefect-flows:$$VERSION \
		LMare/lnd:v0.20.0-beta-custom \
		btcsuite/btcd:v0.25.0"; \
	for img in $$IMAGES; do \
		kind load docker-image $$img --name $(CLUSTER); \
	done
	@# NATS is pulled, not built. "kind load docker-image" fails on a pulled multi-platform image
	@# with the containerd image store, so only the host platform is saved and loaded as an archive.
	@NATS_IMAGE=nats:$$(sed -n 's/^NATS_TAG=//p' .env); \
	ARCHIVE=$$(mktemp); \
	{ docker image inspect $$NATS_IMAGE >/dev/null 2>&1 || docker pull $$NATS_IMAGE; } && \
	docker save --platform linux/$$(docker version --format '{{.Server.Arch}}') -o $$ARCHIVE $$NATS_IMAGE && \
	kind load image-archive $$ARCHIVE --name $(CLUSTER); \
	STATUS=$$?; rm -f $$ARCHIVE; exit $$STATUS

create-cluster:
	@if kind get clusters | grep -q $(CLUSTER); then \
		echo "Cluster '$(CLUSTER)' already exists. Skipping creation."; \
	else \
		kind create cluster --name $(CLUSTER) --config kubernetes/cluster/cluster.yaml; \
		echo "cluster created"; \
	fi

delete-cluster:
	kind delete cluster --name $(CLUSTER)

deploy-manifests:
	kubectl apply -f kubernetes/manifests/namespace.yaml; \
	while [ "$$(kubectl get ns lightning-playground -o jsonpath='{.status.phase}')" != "Active" ]; do sleep 1; done; \
	kubectl apply -R -f kubernetes/manifests; \
	kubectl config set-context --current --namespace=lightning-playground


bake-all:
	docker buildx bake

bake-app:
	docker buildx bake api sidecars data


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

all: check-deps bake-all create-cluster load-images deploy-postgres deploy-manifests deploy-minio deploy-prefect deploy-flows add-in-hosts create-monitoring-cluster
refresh-new-version: bump-version bake-app load-images deploy-manifests

check-deps:
	@command -v docker >/dev/null 2>&1 || { echo "docker is missing"; exit 1; } && \
	command -v kind   >/dev/null 2>&1 || { echo "kind is missing"; exit 1; } && \
	command -v kubectl >/dev/null 2>&1 || { echo "kubectl is missing"; exit 1; } && \
	docker buildx version >/dev/null 2>&1 || { echo "docker buildx is missing"; exit 1; } && \
	helm version >/dev/null 2>&1 || { echo "helm is missing"; exit 1; } && \
	command -v curl >/dev/null 2>&1 || { echo "curl is missing"; exit 1; } && \
	echo "All dependencies are installed."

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
	helm upgrade --install postgres bitnami/postgresql -n lightning-playground \
		--set auth.postgresPassword=superpassword \
		--set auth.username=appuser \
		--set auth.password=apppassword \
		--set auth.database=appdb


deploy-minio:
	helm repo add minio https://charts.min.io/
	helm repo update
	helm upgrade --install minio minio/minio -n data -f kubernetes/helm/minio/values.yaml \
		--set accessKey.password=superpassword \
		--set secretKey.password=superpassword

deploy-prefect:
	# Deploy the prefect server using the official helm chart
	helm repo add prefect https://prefecthq.github.io/prefect-helm
	helm repo update
	helm upgrade --install prefect-server prefect/prefect-server -n data
	# the prefect worker is deployed with the kubernetes manifests, the flows with deploy-flows

# Register the work pool and the deployments of prefect.yaml in the Prefect server (one shot,
# idempotent). Needs the flow image of the current version (bake-app, then load-images for the runs).
# The passwords are read from the cluster Secrets and passed by name, so they are never printed.
# --overwrite resets the work pool to the default Kubernetes base job template.
deploy-flows:
	@IMAGE=LMare/prefect-flows:$$(cat version.txt); \
	docker image inspect $$IMAGE >/dev/null 2>&1 || { echo "image $$IMAGE not found: run 'make bake-app load-images'"; exit 1; }; \
	export PG_PASSWORD="$$(kubectl get secret postgres-postgresql -n lightning-playground -o jsonpath='{.data.password}' | base64 -d)"; \
	export MINIO_ACCESS_KEY="$$(kubectl get secret minio -n data -o jsonpath='{.data.rootUser}' | base64 -d)"; \
	export MINIO_SECRET_KEY="$$(kubectl get secret minio -n data -o jsonpath='{.data.rootPassword}' | base64 -d)"; \
	if [ -z "$$PG_PASSWORD" ] || [ -z "$$MINIO_ACCESS_KEY" ] || [ -z "$$MINIO_SECRET_KEY" ]; then \
		echo "missing value in Secret postgres-postgresql (ns lightning-playground) or minio (ns data)"; exit 1; \
	fi; \
	$(PREFECT_PORT_FORWARD); \
	$(PREFECT_CLI) -e PG_PASSWORD -e MINIO_ACCESS_KEY -e MINIO_SECRET_KEY $$IMAGE \
		sh -c 'prefect work-pool create --type kubernetes mon-pool-k8s --overwrite && prefect --no-prompt deploy --all'

# Create a flow run of the deployment; the worker in the cluster executes it
run-flow:
	@IMAGE=LMare/prefect-flows:$$(cat version.txt); \
	$(PREFECT_PORT_FORWARD); \
	$(PREFECT_CLI) $$IMAGE prefect deployment run elt_master_flow/simnet


.PHONY: load-images create-cluster delete-cluster deploy-manifests add-in-hosts all check-deps \
	bake-all bake-app bump-version refresh-new-version deploy-monitoring-stack deploy-postgres deploy-minio \
	deploy-prefect deploy-flows run-flow
