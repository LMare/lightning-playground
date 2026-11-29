# Image of the Prefect flow runs: Prefect, the Python deps, prefect.yaml and the flow code.
# It is also used as the Prefect CLI by `make deploy-flows` and `make run-flow`.
#
# Single stage on purpose: compiled wheels (pandas, pyarrow) only work with the Python version
# that installed them. Keep the Prefect version equal to the server one (and to the worker image
# in kubernetes/manifests/prefect-worker/).
FROM prefecthq/prefect:3.6.22-python3.11

WORKDIR /opt/prefect

COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

# No PREFECT_API_URL and no ENTRYPOINT here: the worker injects the API URL into each job pod,
# and the entrypoint of the base image is kept.
COPY prefect.yaml ./
COPY flows/ ./flows/
