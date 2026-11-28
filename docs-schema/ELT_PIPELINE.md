# Pipeline ELT : où tu en étais, ce qui bloquait, et la suite

Ce document est pour toi. Il raconte où tu en étais dans la branche ELT (Postgres → MinIO → DuckDB → dbt, orchestré par Prefect sur kind), ce qui bloquait, ce qui a été corrigé, et ce qu'il te reste à construire toi-même.

État des faits : 28 novembre 2026. Tout ce qui est écrit ici vient des fichiers du dépôt et des notes de travail de l'équipe. Quand une cause n'est pas prouvée, elle est marquée **déduit**. La vérification faite (Docker local uniquement, pas le cluster) est décrite dans la partie 4.

## 1. Où tu en étais

| Brique | État | Ce qu'on a vu |
|---|---|---|
| Serveur Prefect (Helm `prefect-server`, namespace `data`) | **fonctionne** | version 3.6.22, base Postgres |
| Worker Prefect (manifeste `prefect-worker`) | **fonctionne** | connecté au serveur, a créé le pool `mon-pool-k8s` |
| Image des flows `prefect-flows` | **à moitié** | construite 9 fois (`v0.4.0-0` à `-8`), mais les imports échouent (B4) |
| Code du flow (extract, load, dbt) | **écrit, jamais exécuté** | aucun déploiement enregistré, aucun flow run |
| Pod DuckDB | **ne démarre pas** | `ImagePullBackOff` : le tag `v0.4.0-6` n'a jamais été construit (B0) |
| Service DuckDB (`/load`, `/dbt/run`) | **jamais atteint** | |
| Modèles dbt | **vides** | `dbt/models/staging/stg_users.sql` et `stg_transactions.sql` |
| `duckdb-sql-server`, événements dans Postgres, dashboard | **jamais commencés** | |

Tu t'es arrêté exactement à la ligne du README « load the flow in the server » (`README.md`, section « Working in progress »). Les deux derniers commits essayaient de résoudre `PREFECT_API_URL` : l'URL était écrite en dur à quatre endroits.

## 2. Comment les pièces s'emboîtent

Avant les blocages, le mécanisme. Chaque notion correspond à un blocage plus bas.

- **Serveur Prefect** : une base et une API. Il garde l'état : les pools, les déploiements, les flow runs. Il n'exécute rien.
- **Work pool** (`mon-pool-k8s`) : une file d'attente nommée, avec un **modèle de job** (base job template). Le modèle décrit à quoi ressemble un Job Kubernetes pour un run : image, namespace, variables d'environnement, commande.
- **Worker** (`prefect-worker`, un Deployment dans le cluster) : un processus qui interroge le serveur, prend les runs prévus dans son pool, et crée **un Job Kubernetes par run**.
- **Déploiement** (`elt_master_flow/simnet`) : un enregistrement dans le serveur. Il dit quel fichier et quelle fonction exécuter (`flows/flows.py:elt_master_flow`), comment retrouver le code (étape `pull`), dans quel pool, et avec quelles **valeurs de job** (image, namespace, variables). Il s'enregistre une fois, avec `prefect deploy`. Ce n'est pas un processus qui tourne.
- **Flow run** : une exécution d'un déploiement. Créée par `prefect deployment run`, ou par un planning.
- **Pod de job** : le conteneur créé par le worker pour un run. Il lance `prefect flow-run execute <id>` avec l'image des flows, puis se connecte à Postgres, MinIO, DuckDB.
- **Image dans kind** : kind n'a pas de registre. Il faut copier l'image dans le nœud avec `kind load docker-image`. Sinon le pod ne la trouve pas.

```
poste (make deploy-flows, make run-flow)
   docker run <image des flows>  ── port-forward 4200 ──┐
                                                        v
cluster kind, namespace data                 prefect-server (API, base)
                                                 ^            |
                                   interroge    |            | crée un Job par run
                                                |            v
                                    prefect-worker          Job -> pod (image des flows)
                                                                  |  Postgres, MinIO, DuckDB
```

Pour la suite : le serveur **stocke** le déploiement, le worker **exécute** les runs, l'image **contient** le code. Les trois doivent être d'accord.

## 3. Tes blocages, de B0 à B6

Chaque blocage suit le même plan : **symptôme**, **cause** (prouvée ou déduite), **ce qui te manquait**, **correction** (fichiers), **vérification**.

### B0. Les images n'existent pas sur le nœud kind

- **Symptôme** : `duckdb-0` reste en `ImagePullBackOff` depuis environ une semaine. Le manifeste demande `v0.4.0-6`.
- **Cause (prouvée)** : ce tag n'a jamais été construit. Seule `v0.4.0-0` existait. Le pod ne pouvait donc rien tirer.
- **Ce qui te manquait** : kind tourne dans un conteneur Docker et a son propre cache d'images. Une image construite sur ton poste n'est pas visible par les pods tant que tu ne l'as pas chargée avec `kind load`. Si l'image est absente, le kubelet essaie de la télécharger ; dans l'état du cluster relevé à l'époque, un nom `LMare/...` absent du nœud menait à une erreur de téléchargement (observé dans les événements, pas reproduit ici).
- **Correction** : aucune modification de code. Les manifestes et `version.txt` sont en `v0.3.1`. Il faut construire les images `v0.3.1` puis les charger (étapes 1 à 5 de la partie 5).
- **Vérifier** (local) : `docker image ls LMare/prefect-flows` et `docker image ls LMare/duckdb-elt-service` montrent `v0.3.1`. (Cluster, lecture seule) : `docker exec lightning-playground-control-plane crictl images | grep -E 'duckdb|prefect-flows'`.

### B1. Le flow n'est jamais enregistré

- **Symptôme** : `prefect deployment ls` ne renvoie rien. Aucun flow run n'a jamais été créé.
- **Cause (prouvée)** : dans le Makefile, la cible `deploy-prefect` lançait `prefect worker start` au premier plan. La recette bloquait là et n'allait jamais jusqu'à `prefect deploy`, qui était commenté. Le `prefect deploy` lancé sur le poste importe aussi le fichier du flow, d'où le `.venv` local.
- **Ce qui te manquait** : un déploiement est une **inscription ponctuelle** dans le serveur. Seul le worker tourne en continu, et il tourne déjà dans le cluster. Ton poste n'a besoin que d'un accès temporaire à l'API pour écrire l'inscription. Il ne doit pas lancer de worker.
- **Correction** :
  - `Makefile` : `deploy-prefect` ne fait plus que l'installation Helm du serveur. Nouvelle cible `deploy-flows` : elle ouvre un `kubectl port-forward` (attendu sur `/api/health`, fermé à la sortie par `trap`), puis lance **l'image des flows** avec `docker run --rm --network host`. Dans l'image, elle exécute `prefect work-pool create --type kubernetes mon-pool-k8s --overwrite` puis `prefect --no-prompt deploy --all`. Le CLI, les dépendances et le code sont donc ceux de l'image : pas de CLI ni de venv locaux.
  - Nouvelle cible `run-flow` (même mécanisme, lance `prefect deployment run elt_master_flow/simnet`).
  - `check-deps` ne demande plus le CLI `prefect`, mais `curl`.
  - `all` appelle `deploy-flows` après `deploy-prefect`. Attention : `all` appelle encore une cible qui n'existe pas (voir partie 5).
- **Vérifier** : `make deploy-flows` deux fois de suite. Les deux passages réussissent et donnent le même identifiant de déploiement. Ensuite, avec un port-forward ouvert (`kubectl port-forward svc/prefect-server 4200:4200 -n data`), tu peux lister les déploiements depuis l'image :
  ```bash
  docker run --rm --network host -e PREFECT_API_URL=http://127.0.0.1:4200/api \
    LMare/prefect-flows:v0.3.1 prefect deployment ls
  ```

### B2. L'URL de l'API est fixée dans l'image

- **Symptôme** : les pods des flows parlaient à la mauvaise URL d'API. Pour « réparer », l'URL avait été écrite à quatre endroits : `Dockerfile` (`ENV`), `entrypoint.sh`, `prefect.yaml`, et le modèle de job.
- **Cause** : **déduite** au départ à partir des commits et des quatre écritures en dur. Le worker lancé sur ton poste avait `PREFECT_API_URL=http://localhost:4200/api`. Un worker Kubernetes transmet **sa propre** URL aux pods qu'il crée. Dans un pod, `localhost` désigne le pod lui-même. **Prouvé localement depuis** : en rendant le manifeste de job avec le code du worker (`prefect-kubernetes==0.7.5`, URL du worker en cluster), l'environnement du job contient exactement l'URL du worker.
- **Ce qui te manquait** : l'environnement d'un job est construit par le worker, à partir de ses propres réglages et des valeurs du déploiement. L'image ne doit pas figer l'URL. Corriger le symptôme (forcer l'URL dans l'image) casse l'usage de l'image hors du cluster, et remplace l'entrypoint de l'image de base.
- **Correction** : suppression de `entrypoint.sh`, de `ENTRYPOINT` et de `ENV PREFECT_API_URL` dans `docker/prefect-flows/Dockerfile`, et du bloc `config:` de `docker/prefect-flows/prefect.yaml`. Le worker du cluster (`kubernetes/manifests/prefect-worker/prefect-worker-deployment.yaml`) reste la seule source de l'URL.
- **Vérifier** :
  ```bash
  docker run --rm LMare/prefect-flows:v0.3.1 sh -c 'echo "PREFECT_API_URL=${PREFECT_API_URL-non defini}"'
  ```
  Doit afficher `non defini`.

### B3. Modèle de job écrit à la main

- **Symptôme** : le pool `mon-pool-k8s` avait un modèle de job fait main, avec les variables `api_url` et `image`. Le manifeste ne les utilisait pas. Le tag de l'image était remplacé par un `sed`, et les jobs n'avaient pas de namespace (ils tombaient dans `default`).
- **Cause** : prouvée à la lecture (`baseJobTemplate.json` et le fichier rendu dans le stash). Le pool a bien reçu ce modèle : après `deploy-flows` il est revenu au modèle par défaut (20 variables), ce qui est prouvé en local.
- **Ce qui te manquait** : un modèle de job est un manifeste Kubernetes avec des placeholders `{{ }}` que le worker remplit à chaque run. L'usage idiomatique de Prefect 3 garde le **modèle par défaut** du pool et met les valeurs propres au déploiement dans `job_variables`, dans `prefect.yaml`.
- **Correction** : suppression de `baseJobTemplate.json`. `--overwrite` remet le pool au modèle par défaut. Dans `prefect.yaml`, le déploiement porte `job_variables` : `image: LMare/prefect-flows:v0.3.1` (un `.yaml`, donc `make bump-version` le met à jour), `image_pull_policy: IfNotPresent` (kind n'a pas de registre), `namespace: data`, et `env`.
- **Vérifier** : `prefect deployment inspect elt_master_flow/simnet` (lancé depuis l'image, comme pour B1), qui doit montrer `namespace=data`, `image=...v0.3.1`, `image_pull_policy=IfNotPresent`, et aucune variable `api_url`.

### B4. Image des flows : version de Python et libpq

- **Symptôme** : dans l'image, `import pandas`, `import pyarrow` et `import psycopg` échouent.
- **Cause (prouvée en local sur l'ancienne image `v0.4.0-8`)** : le `Dockerfile` compilait les dépendances avec `python:3.11-slim`, puis les copiait dans `prefecthq/prefect:3-latest`, qui contient Python 3.12. Résultat : `pandas` ne trouve pas numpy, `pyarrow` ne trouve pas `pyarrow.lib`, et `psycopg` demande `libpq` (la bibliothèque PostgreSQL du système, absente de l'image finale). `v0.4.0-0` avait Python 3.10 et rien de ces paquets.
- **Ce qui te manquait** : une dépendance compilée (un « wheel ») est liée à la version de Python qui l'a construite. Copier des paquets d'une image à une autre n'est sûr que si c'est le **même** interpréteur. Il faut aussi épingler les images de base : `3-latest` change sans prévenir.
- **Correction** : image mono-étape `FROM prefecthq/prefect:3.6.22-python3.11` (même version que le serveur), `pip install -r requirements.txt` dans cette image, `psycopg[binary]` dans `requirements.txt` (la version binaire embarque libpq). Le worker est épinglé sur la même image dans `prefect-worker-deployment.yaml`.
- **Vérifier** :
  ```bash
  docker run --rm LMare/prefect-flows:v0.3.1 python -c "import pandas, pyarrow, psycopg, minio, yaml; print('ok')"
  docker run --rm LMare/prefect-flows:v0.3.1 prefect version
  ```
  Attendu : `ok`, et Prefect `3.6.22`.

### B5. Où se trouve le code, et le chemin de `tables.yaml`

- **Symptôme** : le flow ne peut pas lire `tables.yaml`. Le fichier est dans `/opt/prefect/flows/`, mais la lecture se fait sur un chemin relatif.
- **Cause (prouvée à la lecture)** : `utils.py` ouvrait `"tables.yaml"`, donc relatif au répertoire courant du processus. Depuis `/opt/prefect`, cela donne une `FileNotFoundError`. Côté déploiement, `prefect.yaml` n'avait pas d'étape `pull` explicite (`pull: []`) et contenait des clés (`work_dir`, `flow_run_start_dir`) que Prefect ne lit pas (**déduit**, vérifié ensuite avec `prefect deployment inspect`).
- **Ce qui te manquait** : un chemin relatif se résout depuis le répertoire **courant**, pas depuis le fichier qui contient le code. Et l'étape `pull` est ce qui dit au run où se trouve son code. Ici le code est dans l'image, donc l'étape est simplement « travailler dans `/opt/prefect` ».
- **Correction** : `docker/prefect-flows/flows/utils.py` lit `TABLES_CONFIG_PATH = Path(__file__).parent / "tables.yaml"`. `prefect.yaml` a la pull step `prefect.deployments.steps.set_working_directory` avec `directory: /opt/prefect`, et les clés inutiles sont supprimées.
- **Vérifier** :
  ```bash
  docker run --rm -w / LMare/prefect-flows:v0.3.1 python -c "import sys; sys.path.insert(0,'/opt/prefect'); from flows import utils; print(utils.read_tables_config().keys())"
  ```
  Attendu : `dict_keys(['users'])`, depuis le répertoire `/`.

### B6. Les réglages de connexion ne mènent nulle part

- **Symptôme** : les valeurs par défaut de `flows/config.py` ne correspondent à aucun service : `postgres.data...` (le Postgres est dans `lightning-playground`), `duckdb-elt-service` sur le port 80 (le seul Service est `duckdb-headless` sur 8000), et des identifiants MinIO `minio`/`minio123` qui ne sont pas ceux du cluster.
- **Cause** : prouvée à la lecture pour les noms DNS. Les Secrets et les Services existent (vérifié en lecture seule). Pour MinIO, **déduit** : le chart `minio/minio` lit `rootUser` et `rootPassword`, pas `accessKey.password` et `secretKey.password` que passe le Makefile. Le chart a donc généré ses propres identifiants dans le Secret `minio`.
- **Ce qui te manquait** : une valeur par défaut dans le code n'est pas une configuration. Chaque environnement injecte ses adresses et ses secrets, et les secrets viennent de là où la plateforme les stocke, pas de git.
- **Correction** : `prefect.yaml` met dans `job_variables.env` le `PG_CONN` (nom DNS du service Postgres, port 5432, base `appdb`, utilisateur `appuser`), `DUCKDB_SERVICE=http://duckdb-headless.data.svc.cluster.local:8000`, `MINIO_ENDPOINT=minio.data.svc.cluster.local:9000`, et les mots de passe sous forme de modèles `"{{ $PG_PASSWORD }}"`, `"{{ $MINIO_ACCESS_KEY }}"`, `"{{ $MINIO_SECRET_KEY }}"`. `make deploy-flows` lit les valeurs dans les Secrets (`postgres-postgresql` dans `lightning-playground`, `minio` dans `data`) et les passe à `docker run -e` **par leur nom**. Le modèle ne contient aucun secret. Attention : une variable absente laisse le texte `{{ $NAME }}` tel quel, sans erreur ; c'est pour cela que le Makefile vérifie que les valeurs ne sont pas vides.
- **Limite** : la valeur `PG_CONN` est une URL. Un mot de passe contenant `@ : / ? # %` la casserait.
- **Vérifier** : après `make deploy-flows`, `prefect deployment inspect elt_master_flow/simnet` (lancé depuis l'image, comme pour B1) montre les valeurs résolues. **Ne colle pas cette sortie quelque part** : elle contient les mots de passe en clair. Sur le cluster, l'erreur attendue du run (partie 5, étape 8) doit prouver que la connexion à Postgres réussit ; ce n'est pas encore observé. Rien ne prouve encore que MinIO accepte les identifiants.

### Accepté pour l'instant

Les mots de passe résolus sont stockés **en clair** dans la base Prefect (variables de job), et visibles dans l'interface et dans la spécification du pod. C'est un compromis connu, à traiter avec les blocs Secret de Prefect (exercice E6).

## 4. Ce qui est vérifié, et ce qui ne l'est pas

Vérifié **en local avec Docker uniquement** (serveur Prefect 3.6.22 et Postgres de test sur un réseau Docker dont les alias sont les vrais noms DNS du cluster) :

- Les images se construisent (avec un tag temporaire, pas `v0.3.1`). `LMare/duckdb-elt-service` répond `{"status":"ok"}` sur `/health`.
- L'image des flows : Python 3.11, Prefect 3.6.22, imports et `pip check` corrects, pas de `PREFECT_API_URL` figée, entrypoint de l'image de base, flow chargé depuis son point d'entrée, `tables.yaml` lu depuis `/`.
- `make deploy-flows` (deux fois, idempotent) et `make run-flow`, avec un faux `kubectl` pour fournir les Secrets et remplacer le port-forward par un proxy TCP. Les chemins d'échec (valeur de Secret vide, port déjà pris, image absente) s'arrêtent avec un message et un code non nul.
- Un run simulé (commande exacte du pod) se connecte à Postgres et échoue sur `column "updated_at" does not exist`. C'est la limite attendue (E1).

Non vérifié :

- **Tout ce qui touche au cluster** : le vrai `kubectl port-forward`, les vraies valeurs de Secrets, `kind load` des nouvelles images, la création du pod de job par le worker en direct, la connectivité pod → services.
- **MinIO** : son image n'a pas pu être tirée depuis ce poste (erreur 401 du registre). Aucun MinIO local n'a tourné. Sur le cluster, le bucket `raw` n'existe pas (E3) ; le code avale l'erreur de `read_state`. Les identifiants MinIO ne sont donc **pas** prouvés.
- L'interruption par Ctrl-C pendant `deploy-flows` et `run-flow` n'a pas été testée.
- Le modèle de job par défaut vient du registre de collections de Prefect : celui du cluster peut différer légèrement de la copie locale.

## 5. Commandes sur le cluster, dans l'ordre

Avant de commencer, vérifie que tu es sur le bon contexte. Ces commandes ne modifient rien :

```bash
kubectl config current-context                  # attendu : kind-lightning-playground
kubectl get pods,svc,statefulset,deploy -n data
helm list -n data                               # voir l'avertissement sur prefect-worker
kubectl describe pod duckdb-0 -n data | tail -20   # les événements expliquent l'ImagePullBackOff
kubectl logs deploy/prefect-worker -n data --tail=50
# noms des clés seulement, sans afficher les valeurs
kubectl get secret postgres-postgresql -n lightning-playground -o go-template='{{range $k,$_ := .data}}{{$k}}{{"\n"}}{{end}}'
kubectl get secret minio -n data -o go-template='{{range $k,$_ := .data}}{{$k}}{{"\n"}}{{end}}'
```

Attendu avant de commencer : `duckdb-0` en `ImagePullBackOff`, `prefect-worker` et `prefect-server` en `Running`. Les clés attendues sont `password` (Postgres) et `rootUser`, `rootPassword` (MinIO).

Ensuite, dans cet ordre :

1. `make bake-app` : construit `api`, `sidecars` et `data` avec la version `v0.3.1` (`docker buildx bake data` ne construit que les deux images des flows et DuckDB).
2. Charger seulement les images ELT dans kind :
   ```bash
   kind load docker-image LMare/prefect-flows:v0.3.1 LMare/duckdb-elt-service:v0.3.1 --name lightning-playground
   ```
   (`make load-images` fonctionne aussi, mais il recharge tout.)
3. Appliquer seulement le worker et DuckDB :
   ```bash
   kubectl apply -f kubernetes/manifests/prefect-worker/ -f kubernetes/manifests/duckdb/
   ```
4. Supprimer le pod DuckDB, car un StatefulSet ne remplace pas seul un pod bloqué sur une mauvaise image :
   ```bash
   kubectl delete pod duckdb-0 -n data
   ```
5. Attendre :
   ```bash
   kubectl rollout status deployment/prefect-worker -n data
   kubectl rollout status statefulset/duckdb -n data
   ```
6. Enregistrer le déploiement : `make deploy-flows`. Cela modifie seulement l'état du serveur Prefect (pool remis au modèle par défaut, déploiement enregistré). Si le port 4200 est pris : `make deploy-flows PREFECT_PORT=4201`.
7. Lancer un run : `make run-flow`.
8. Suivre :
   ```bash
   kubectl get jobs,pods -n data -w
   kubectl logs -n data job/<nom du job affiché par kubectl get jobs>
   ```
   **Attendu** : le run du flow est en échec sur `column "updated_at" does not exist`. C'est la limite attendue : l'image, le worker, le pool, le déploiement, le code et la connexion à Postgres fonctionnent. Le fichier des données n'a pas encore la colonne (E1).

### Avertissements

- **Ne lance pas `make deploy-manifests`** pour cette étape. Il applique tous les manifestes et règle le contexte sur `lightning-playground`. L'API et les sidecars en cours d'exécution (tag `dev-refonte-ihm`) passeraient en `v0.3.1`. Utilise les `kubectl apply` ciblés ci-dessus.
- **`make deploy-flows` doit être relancé** après chaque montée de version (`make bump-version`, `make refresh-new-version`) et après chaque changement du code du flow. `refresh-new-version` ne l'appelle pas. Sinon le serveur garde l'ancien tag : si cette image est encore sur le nœud, les runs exécutent silencieusement l'ancien code.
- **Le Job Kubernetes affiche `Completed` alors que le flow run est `Failed`**. Le conteneur se termine avec le code 0, car Prefect a géré l'échec. Lis l'état dans les logs du job ou dans l'interface Prefect, pas dans `kubectl get jobs`.
- **Ne lance pas `make all`** : la cible appelle `create-monitoring-cluster`, qui n'est pas définie (problème déjà présent avant cette branche).
- **Le release Helm `prefect-worker` est périmé** (chart `2023.04.05`), et il existe peut-être aussi un release `prefect-agent` dans `data`. **Ne fais pas `helm uninstall prefect-worker` à l'aveugle** : ce release a créé un ServiceAccount, un Role, un RoleBinding et un Deployment portant le même nom que ceux que `kubectl apply` gère aujourd'hui. Le désinstaller risque de les supprimer. Commence par `helm get manifest prefect-worker -n data` (lecture seule) et décide ensuite.
- **Si les états des jobs ne se mettent jamais à jour** (le worker affiche des erreurs de connexion au watch Kubernetes), redémarre le worker : `kubectl rollout restart deployment/prefect-worker -n data`.
- Les mots de passe de développement écrits dans le Makefile (`deploy-postgres`, `deploy-minio`) sont dans git. Ne les recopie pas ailleurs. Les secrets réels restent dans le cluster.

## 6. La suite, à faire toi-même

Ce sont des exercices. Je te donne des pistes, pas les solutions. Les fichiers cités sont ceux du dépôt.

- **E1 Contrat de données source.** La table `users` n'a pas `updated_at` (`migrations/0001`), alors que `tables.yaml` et la fusion DuckDB l'exigent. Pistes : une migration `0002`, ou un autre curseur. La cible du README (« trace event in postgres ») est peut-être la bonne : des événements écrits par l'API. Dans l'architecture hexagonale, c'est un port sortant dans `business/`, un adaptateur dans `infra/postgres`, et une migration. Demande-toi quels événements (paiements, canaux) et quel horodatage.
- **E2 État incrémental.** `flows.py:43` réécrit l'état tel qu'il a été lu, il n'est jamais mis à jour. Au premier run, `last_run` vaut `None`, qui devient la chaîne `'None'` dans la requête (`utils.py:52-53`). Les paramètres sont substitués comme des chaînes. Pistes : les paramètres de requête de psycopg ; que doit contenir `state.json` après un chargement réussi ?
- **E3 MinIO.** Le bucket `raw` n'est jamais créé, et les identifiants sont à vérifier (B6). Pistes : la clé `buckets:` du chart, ou `bucket_exists` / `make_bucket` dans le flow.
- **E4 Chargement DuckDB.** Le flow envoie `exports/<table>/...` (`flows.py:101`), alors que l'objet est rangé sous `<table>/...` dans le bucket (`utils.py:75`). `httpfs`, `s3_url_style='path'` et l'endpoint ne sont pas configurés. `MERGE INTO` demande DuckDB 1.4 et une table cible existante. `table_name` est interpolé dans le SQL. Le nom d'hôte `minio-0.minio-headless` n'existe pas en mode standalone (**déduit**).
- **E5 dbt.** `dbt_utils.py` utilise `cwd="/dbt"`, mais le projet est dans `/service/dbt`, sans `--profiles-dir`. `profiles.yml` écrit un autre fichier DuckDB (`/data/warehouse.duckdb`) que celui du chargement. Un fichier DuckDB n'a qu'un seul écrivain. Les modèles sont vides.
- **E6 Idiomes Prefect.** Les tâches appelées avec `.fn()` sont des fonctions simples : pas de relance, pas de tâche dans l'interface. Les plannings se mettent dans `prefect.yaml`. Les blocs Secret de Prefect remplaceraient les variables passées au déploiement (qui sont en clair).
- **E7 Service de lecture.** `duckdb-sql-server`, puis le dashboard (README). Pose-toi la question : comment lire DuckDB pendant qu'un chargement écrit dedans ?
- **E8 Hygiène.** Épingler `requirements.txt` et les versions des charts Helm. Remplacer le `ClusterRole` par un `Role` namespacé (`kubernetes/manifests/prefect-worker/rbac.yaml`) une fois que les jobs tournent dans `data`. Sortir les mots de passe de développement du Makefile et de `flows/config.py`. Le worker installe encore `prefect-kubernetes` avec `pip` à chaque démarrage : il dépend donc d'internet ; épingle-le dans l'image.

## 7. Le stash

Ton travail non commité du dossier `docker/` (et les règles `.gitignore` associées) est **dans un stash**, créé le 28 novembre 2026 à ta demande avec `git stash push --all -- .gitignore docker`. Son message est « feature/elt-pipeline: dossier docker/ non commité (ELT duckdb/prefect) + règles .gitignore associées ». Le `.venv` et les `__pycache__` ont été retirés de l'arbre de travail : **ils n'existent plus que dans ce stash**. Sur le disque, il ne reste que des dossiers vides.

Le stash contient trois choses :

- la modification de `.gitignore` (5 lignes ajoutées, la partie suivie) ;
- `docker/prefect-flows/base_job_template_rendered.json` : le résultat du `sed` du Makefile (avec le tag `v0.4.0-8`). Fichier généré. Il prouve que `make deploy-prefect` avait été lancé jusqu'à cette étape ;
- le `.venv` Python (18345 fichiers) et les `__pycache__` de `flows/`, dans le troisième parent du stash (`stash@{0}^3`). Tu avais créé ce venv pour que le CLI `prefect` et `prefect deploy` fonctionnent sur le poste. La correction rend ce venv inutile, puisque le CLI tourne dans l'image.

Aucun de ces fichiers n'est nécessaire au pipeline. Mais ils ne sont pas perdus tant que le stash existe.

Pour retrouver le stash, ne compte pas sur `stash@{0}` : l'index peut changer. Cherche-le par son message :

```bash
git stash list
# repère la ligne avec « dossier docker/ non commité », puis (remplace N par son numéro) :
git stash show --stat stash@{N}
git show --stat 'stash@{N}^3'
```

Attention : `git show --stat 'stash@{N}^3'` affiche environ 18000 lignes (le venv). Pour compter sans tout afficher : `git show --stat 'stash@{N}^3' | tail -1`.

Pour le supprimer, si tu n'en as plus besoin : `git stash drop stash@{N}`. **C'est destructif et ça détruit aussi le `.venv` et les `__pycache__`.** Le commit reste récupérable avec `git fsck --unreachable` tant que `git gc` ne l'a pas purgé. Ne compte pas dessus : traite cette action comme irréversible. Sauvegarde d'abord ce que tu veux garder, par exemple avec `git checkout stash@{N} -- .gitignore`, ou en restaurant le dossier depuis `stash@{N}^3`.

## 8. Le rebase

- La branche actuelle est `feature/elt-pipeline-rebase`. Elle a été créée à partir de `feature/refonte-ihm` (`ced54300`), sur laquelle on a rejoué les 12 commits de ton ancienne branche. La branche **`feature/elt-pipeline` d'origine n'a pas été modifiée**. Le commit de correction est `0b5d9f45`.
- Décisions sur les conflits (détail dans `.agent-team/elt-pipeline/03-rebase.md`, fichier local : il n'est pas versionné et n'existe que sur ta machine) :
  - `.env`, `version.txt` : la base l'emporte (`v0.3.1`).
  - Le backend est devenu `api` ; le frontend (Dockerfile et manifeste) est supprimé, car il n'y a plus de service frontend.
  - `docker/sidecar/Dockerfile` redevient `sidecar/Dockerfile` ; les `Dockerfile` des anciens `docker/backend` et `docker/frontend` sont supprimés.
  - `dbt-runner` est remplacé par `duckdb-elt-service` ; `prefect-agent` (obsolète dans Prefect 3) est remplacé par le worker.
  - `make deploy` est renommé `make deploy-manifests` dans le Makefile, le README et les références.
  - Le dossier `docker/` est suivi par git sur cette branche (CLAUDE.md disait le contraire, c'est corrigé).

## Voir aussi

Les fichiers `.agent-team/` sont locaux : ils ne sont jamais versionnés et n'existent que sur ta machine.

- `.agent-team/elt-pipeline/01-design.md` : le diagnostic complet, avec les cas de test.
- `.agent-team/elt-pipeline/03-impl.md` : ce qui a été changé et vérifié.
- `.agent-team/elt-pipeline/04-review.md` : la revue, avec les points restants.
