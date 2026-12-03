# Kubernetes Architecture - Lightning Playground

## Vue d'ensemble

```
┌─────────────────────────────────────────────────────────────┐
│                  KIND Cluster (Local K8s)                   │
│                                                              │
│  ┌────────────────────────────────────────────────────────┐ │
│  │              Namespace: lightning-playground            │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  API Deployment (2 pods - 2 containers)         │   │ │
│  │  │  ├─ Container: api (app :8080, ops :9090)       │   │ │
│  │  │  ├─ Container: sidecar (cert/secret mgmt)       │   │ │
│  │  │  ├─ Volume: lnd-shared-data (emptyDir)          │   │ │
│  │  │  ├─ Service: api (ClusterIP, ports api          │   │ │
│  │  │  │   and ops)                                   │   │ │
│  │  │  └─ Ingress: app-ingress (HTTP 80 -> api)       │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  BTCD StatefulSet (1 pod)                       │   │ │
│  │  │  ├─ Pod: btcd-0                                 │   │ │
│  │  │  ├─ PVC: btcd-data (persistent blockchain)      │   │ │
│  │  │  ├─ Service: btcd-headless (DNS: btcd-0)        │   │ │
│  │  │  └─ ConfigMap: btcd-config                      │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  LND StatefulSet (4 pods)                       │   │ │
│  │  │  ├─ Pod: lnd-0 (LND node + sidecar)             │   │ │
│  │  │  ├─ Pod: lnd-1 (LND node + sidecar)             │   │ │
│  │  │  ├─ Pod: lnd-2 (LND node + sidecar)             │   │ │
│  │  │  ├─ Pod: lnd-3 (LND tower)                      │   │ │
│  │  │  ├─ PVCs: lnd-0-data, lnd-1-data, etc...       │   │ │
│  │  │  └─ Service: lnd-headless (DNS: lnd-0.lnd-...) │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  LNDTower Deployment (1 pod)                    │   │ │
│  │  │  ├─ Pod: lndtower-xxx                           │   │ │
│  │  │  ├─ PVC: tower-data (watchtower backups)        │   │ │
│  │  │  └─ Service: lndtower (ClusterIP)               │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  NATS Deployment (1 pod, core NATS)             │   │ │
│  │  │  ├─ Pod: nats-xxx (notifications SSE entre pods)│   │ │
│  │  │  ├─ ConfigMap: nats-config (sans JetStream)     │   │ │
│  │  │  └─ Service: nats (ClusterIP, port 4222)        │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  RBAC (Role-Based Access Control)               │   │ │
│  │  │  ├─ ServiceAccount: api-service-account         │   │ │
│  │  │  ├─ ServiceAccount: btcd-service-account        │   │ │
│  │  │  ├─ ServiceAccount: lnd-service-account         │   │ │
│  │  │  ├─ Roles: pod-reader, secret-reader            │   │ │
│  │  │  └─ RoleBindings: Connect roles to accounts     │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  │                                                          │ │
│  │  ┌─────────────────────────────────────────────────┐   │ │
│  │  │  Secrets (mTLS Certificates)                    │   │ │
│  │  │  ├─ btcd-secret: RPC certs                      │   │ │
│  │  │  ├─ lnd-secret: TLS certs                       │   │ │
│  │  └─────────────────────────────────────────────────┘   │ │
│  └────────────────────────────────────────────────────────┘ │
│                                                              │
└─────────────────────────────────────────────────────────────┘
```

---

## Différences Docker-Compose vs Kubernetes

| Aspect | Docker-Compose | Kubernetes |
|--------|---|---|
| **Interface** | Servie par l'API (port 8080, publié en 3000) | Servie par l'API, exposée par `app-ingress` (pas de service frontend) |
| **API** | Single container | Deployment with sidecar (2 containers, 2 replicas) |
| **BTCD** | Service | StatefulSet + PVC (persistent blockchain) |
| **LND** | 2 services | StatefulSet without a fixed replica count (4 at first, then `make ensure-lnd-nodes` and the Users page of the api only scale up) |
| **NATS** | Service `nats` (hors compose, rien publié) | Deployment (1 pod, sans volume) + Service `nats` (ClusterIP) |
| **Mailpit** (fausse boîte mail, simnet) | Service `mailpit`, inbox sur `127.0.0.1:8025` seulement, SMTP non publié | Deployment (1 pod, en mémoire) + Service `mailpit` (ClusterIP 1025/8025), pas d'ingress : `kubectl port-forward svc/mailpit 8025:8025` |
| **Réseau** | Docker bridge | Service DNS (lnd-0.lnd-headless.svc.cluster.local) |
| **Volumes** | Named volumes | PersistentVolumeClaim (PVC) |
| **Certificats** | Fichiers partagés | Kubernetes Secrets |
| **Sécurité** | - | RBAC + ServiceAccounts |

---

## Types de ressources Kubernetes utilisées

### 1. **Deployment** (Stateless)
```yaml
# API (UI + API) - répliques identiques
kind: Deployment
replicas: 2

# NATS - serveur de notifications (core NATS, sans état : pas de StatefulSet)
kind: Deployment
replicas: 1
```

**Usage** : Services sans état (peuvent être redémarrés/replaced)

### 2. **StatefulSet** (Stateful)
```yaml
# BTCD & LND - identité stable, persistence
kind: StatefulSet
# lnd : pas de `replicas` dans le manifeste (le nombre appartient au cluster) ;
# `make ensure-lnd-nodes` le monte au moins à 4, la page Users de l'api ajoute des nœuds (Role api-lnd-scaler)
```

**Usage** : Services avec état persistent (blockchain, wallets, channels)

**Avantages** :
- Noms de pods stables (`lnd-0`, `lnd-1`, etc.)
- DNS stable (`lnd-0.lnd-headless`)
- PVC liés à chaque pod

### 3. **Service**
```yaml
# Types utilisés:
- ClusterIP (default) - api (ports `api` 8080 et `ops` 9090), nats (port 4222), mailpit (ports 1025 SMTP et 8025 inbox, jamais derrière l'ingress)
- Headless - btcd-headless, lnd-headless (DNS direct)
```

### 4. **Ingress**
```yaml
# Expose l'application (port app de l'API) au monde extérieur
app-ingress  (host lightning-playground.local, service api, port api)
  ├─ HTTP: /
  └─ annotations: proxy-buffering off, proxy-read-timeout 3600 (SSE)
# Le port ops (/health, /ready, /metrics) n'est pas routé par l'ingress
```

### 5. **PersistentVolumeClaim (PVC)**
```yaml
# Stockage persistant
- btcd-data (blockchain)
- lnd-0-data, lnd-1-data, lnd-2-data, lnd-3-data (wallets)
- tower-data (watchtower backups)
```

### 6. **ServiceAccount + RBAC**
```yaml
# Sécurité: Chaque service a son identité
- api-service-account
- btcd-service-account
- lnd-service-account

# Avec Roles/RoleBindings pour accéder aux secrets

# Role api-lnd-scaler (api-role.yaml, api-rolebinding.yaml) : get/update de
# statefulsets/scale, resourceNames lnd, rien d'autre. Utilisé par l'api pour ajouter un nœud.
```

Le pod `api` désactive le montage automatique du jeton (`automountServiceAccountToken: false`) et monte un volume projeté `kube-api-access` (jeton de 3607 s, `ca.crt`, namespace) en lecture seule dans les conteneurs `api` et `sidecar`, pas dans `debug`. Le `sidecar` en a besoin pour lire et surveiller le Secret `lnd-credentials` ; conséquence : il peut aussi scaler `lnd`, comme l'api (même ServiceAccount).

Les sidecars (`sidecar-api`, `sidecar-lnd`) ne s'arrêtent plus sur une erreur : chaque étape est rejouée (`sidecar/retry.go`, 1 s doublant jusqu'à 30 s) et la surveillance du Secret se réarme quand le watch se ferme.

### 7. **Secret**
```yaml
# Certificats TLS/mTLS
- btcd-secret (RPC certificates)
- lnd-secret (TLS certificates)
```

### 8. **ConfigMap**
```yaml
# Configuration BTCD
- btcd-cm1-configmap
```

---

## Architecture réseau Kubernetes

### DNS Resolution
```
API pod appelle LND:
  api → lnd-0.lnd-headless.lightning-playground.svc.cluster.local:10009
            ↓
  Kubernetes DNS résout en IP du pod lnd-0
            ↓
  gRPC connection établie

Format DNS: <pod-name>.<headless-service>.<namespace>.svc.cluster.local
```

### Service Types utilisés

**1. Headless Service (StatefulSet)**
```yaml
clusterIP: None  # Pas de load balancing, DNS direct
# Utilisé pour: btcd-headless, lnd-headless
# Raison: Besoin identités stables et DNS pod-level
```

**2. ClusterIP Service (Deployment)**
```yaml
clusterIP: <auto>  # Load balancer sur pods
# Utilisé pour: api, nats, lndtower
# Raison: Pods peuvent être remplacés, service IP reste stable
```

---

## Container Sidecars

### API Pod (2 containers)
```yaml
containers:
  - name: api
    image: LMare/lightning-playground-api:v0.2.0-14
    ports:
      - containerPort: 8080  # app (pages, fragments, JSON, SSE, assets)
      - containerPort: 9090  # ops (/health, /ready, /metrics)
    volumeMounts:
      - name: lnd-shared-data
        mountPath: /app/node-storage
  
  - name: sidecar
    image: LMare/lightning-playground-sidecar-api:v0.2.0-14
    # Role: Gère les certificats/secrets LND
    #       Partage les données avec l'API via volume emptyDir
```

**Pourquoi 2 containers ?**
- API: Logique application
- Sidecar: Gestion certificats TLS/mTLS (injection sécurisée)
- Volume partagé: Communication inter-container

### LND Pod (2 containers) - Optionnel
LND containers peuvent aussi avoir des sidecars pour les certificats.

---

## Volumes & Persistence

### emptyDir (Éphémère)
```yaml
# API deployment
volumes:
  - name: lnd-shared-data
    emptyDir: {}  # Créé à la création du pod, détruit à la suppression
```

**Usage** : Données temporaires entre containers

### PersistentVolumeClaim (Persistant)
```yaml
# BTCD StatefulSet
volumeClaimTemplates:
  - metadata:
      name: btcd-data
    spec:
      accessModes: [ "ReadWriteOnce" ]
      resources:
        requests:
          storage: 10Gi

# LND StatefulSet (1 par replica)
volumeClaimTemplates:
  - metadata:
      name: lnd-data
    spec:
      accessModes: [ "ReadWriteOnce" ]
      resources:
        requests:
          storage: 5Gi
```

**Avantage** : Si un pod redémarre, les données persistent

---

## RBAC & Sécurité

### ServiceAccounts
Chaque service a son identité Kubernetes :

```yaml
# api-service-account.yaml
kind: ServiceAccount
metadata:
  name: api-service-account
  namespace: lightning-playground

# btcd-service-account.yaml
kind: ServiceAccount
metadata:
  name: btcd-service-account

# lnd-service-account.yaml
kind: ServiceAccount
metadata:
  name: lnd-service-account
```

### Roles & RoleBindings
```yaml
# lnd-role.yaml
kind: Role
metadata:
  name: lnd-role
rules:
  - apiGroups: [""]
    resources: ["secrets"]
    verbs: ["get", "list", "watch"]

# lnd-rolebinding.yaml
kind: RoleBinding
metadata:
  name: lnd-rolebinding
roleRef:
  kind: Role
  name: lnd-role
subjects:
  - kind: ServiceAccount
    name: lnd-service-account
```

**Sécurité** : Chaque service accède **seulement** aux secrets dont il a besoin

---

## Secrets (Certificats TLS)

```yaml
# btcd-secret.yaml
kind: Secret
metadata:
  name: btcd-secret
  namespace: lightning-playground
type: Opaque
data:
  rpc.cert: <base64-encoded-cert>
  rpc.key: <base64-encoded-key>

# lnd-secret.yaml
kind: Secret
metadata:
  name: lnd-secret
type: Opaque
data:
  tls.cert: <base64-encoded-cert>
  tls.key: <base64-encoded-key>
```

**Montage dans pods** :
```yaml
volumeMounts:
  - name: btcd-certs
    mountPath: /root/.btcd
    readOnly: true
```

---

## Scalabilité & Limitations

### Actuellement
```yaml
# api-deployment.yaml
replicas: 2  # Les notifications SSE passent par NATS (NATS_URL), pas par la mémoire d'un pod

# nats (kubernetes/manifests/nats/)
replicas: 1  # Un seul serveur NATS, sans clustering : une panne de NATS rend les pods API non prêts
strategy: Recreate  # pas de rollout en parallèle : deux serveurs non groupés ne se voient pas

# lnd-statefulset.yaml
# pas de `replicas` : voir `make ensure-lnd-nodes` (ne fait que monter)
# - lnd-0, lnd-1, lnd-2, lnd-3 = nœuds Lightning
# (Watchtower sera ajoutée plus tard)
```

### Notifications entre les pods de l'API
- Chaque pod API publie ses notifications sur NATS (`nats://nats.lightning-playground.svc.cluster.local:4222`, variable `NATS_URL` du conteneur `api`) et reçoit toutes celles du sujet `lp.notify.>` ; il livre ensuite à ses propres clients SSE. Aucune affinité de session n'est nécessaire à l'ingress : le flux SSE et la requête de paiement peuvent tomber sur des pods différents.
- NATS est en core NATS : pas de volume, pas de persistance. Une notification n'est pas rejouée après une coupure.
- Les sondes du pod API : `/health` (liveness) ne dépend pas de NATS ; `/ready` (readiness) répond 503 si NATS n'est pas connecté.
- Le port de monitoring de NATS (8222, `/healthz`) sert aux sondes du Deployment NATS ; il n'est ni dans le Service ni dans l'ingress.
- Le tag de l'image NATS est fixé dans `.env` (`NATS_TAG`) et dans `nats-deployment.yaml` : les deux doivent rester identiques.
- Le Deployment NATS n'est pas un StatefulSet car il ne garde rien. Passer à JetStream demandera un StatefulSet avec ses `volumeClaimTemplates` dès le départ.

### Pour scaler l'API
Tous les pods doivent pointer vers le même NATS (`NATS_URL`). Chaque pod reçoit toutes les notifications et les filtre : acceptable à cette échelle. Seuls 2 réplicas ont été vérifiés.

---

## Flux de déploiement

```
1. Créer namespace
   kubectl create namespace lightning-playground

2. Créer ConfigMaps & Secrets
   kubectl apply -f btcd-secret.yaml
   kubectl apply -f lnd-secret.yaml
   kubectl apply -f btcd-cm1-configmap.yaml

3. Créer RBAC
   kubectl apply -f *-service-account.yaml
   kubectl apply -f *-role*.yaml

4. Créer services (headless)
   kubectl apply -f *-service-headless.yaml

5. Créer PVCs
   kubectl apply -f *-persistentvolumeclaim.yaml

6. Créer workloads
   kubectl apply -f btcd-statefulset.yaml
   kubectl apply -f lnd-statefulset.yaml
   kubectl apply -f api-deployment.yaml

7. Créer Ingress
   kubectl apply -f api-ingress.yaml

8. Vérifier
   kubectl get pods -n lightning-playground
   kubectl logs pod/api-xxx -n lightning-playground
```

---

## Accès local (KIND)

### Port Forwarding
```bash
# Accéder à l'application (UI + API, port app)
kubectl port-forward service/api 8080:8080 -n lightning-playground

# Accéder aux sondes et métriques (port ops, interne)
kubectl port-forward service/api 9090:9090 -n lightning-playground
```

### Ingress (cluster.yaml)
```yaml
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: 80    # HTTP
        hostPort: 80
      - containerPort: 443   # HTTPS
        protocol: TCP
```

Permet d'accéder via `localhost` directement

---

## Différences K8s vs Docker-Compose clés

| Point | Docker-Compose | Kubernetes |
|-------|---|---|
| **Découverte service** | Hostname DNS | Kubernetes DNS + Service IP |
| **Stockage** | Volumes nommés | PersistentVolume + PersistentVolumeClaim |
| **Sécurité** | - | RBAC + Secrets + ServiceAccounts |
| **Scalabilité** | Replicas manuels | ReplicaSets/StatefulSets auto |
| **Rolling updates** | Manuel | Automatique |
| **Health checks** | Optionnel | Liveness/Readiness probes |
| **Réseau** | Bridge unique | Multi-pod, Services, Ingress |
