# Provost Helm chart

Runs Provost on Kubernetes: the API and background workers, database migrations, and optionally a first admin account. The image is `ghcr.io/vizentro-labs/provost`, published for each release tag. The chart's `appVersion` picks the matching tag.

You need a Kubernetes cluster (the chart uses `autoscaling/v2` and `policy/v1`, so 1.23 or later), Helm 3, and PostgreSQL 15 or later. For a quick look, the chart can run a bundled PostgreSQL instead.

The chart is not published to a chart repository yet. Install it from a clone of this repository (or check out a release tag to pin a version):

```bash
git clone https://github.com/vizentro-labs/provost
cd provost
```

## Try it

[`values-evaluation.example.yaml`](values-evaluation.example.yaml) runs one pod and a bundled PostgreSQL.

```bash
helm install provost charts/provost -n provost --create-namespace \
  -f charts/provost/values-evaluation.example.yaml \
  --set postgresql.password="$(openssl rand -hex 16)" \
  --set secrets.SECRET_KEY="$(openssl rand -base64 32)"

kubectl -n provost port-forward svc/provost 8080:80
```

Open <http://localhost:8080/> and create the admin account. Until it exists, anyone who can reach the service can create it.

The bundled PostgreSQL has no backups and no high availability. Remove it with `helm uninstall provost -n provost`, then delete its volume with `kubectl -n provost delete pvc data-provost-postgresql-0`.

## Production

[`values-production.example.yaml`](values-production.example.yaml) uses an external database, separate API and worker pods, autoscaling, an ingress and email. Copy it, edit it, and create the Secrets it refers to first:

```bash
kubectl create namespace provost
kubectl -n provost create secret generic provost-db \
  --from-literal=PROVOST_DATABASE_URL='postgres://provost:...@db.internal:5432/provost?sslmode=require'
kubectl -n provost create secret generic provost-app \
  --from-literal=PROVOST_SECRET_KEY="$(openssl rand -base64 32)" \
  --from-literal=PROVOST_SMTP_PASSWORD='...'

helm install provost charts/provost -n provost -f my-values.yaml
```

To upgrade, check out the new release tag and run `helm upgrade` with the same values file. Migrations run automatically.

## Values

Every Provost setting is an environment variable named `PROVOST_*`; [`backend/README.md`](../../backend/README.md) lists them. In the chart, plain settings go under `config:` and secret ones under `secrets:` or in your own Secret (`existingSecret:`), without the `PROVOST_` prefix.

| Value | Default | What it does |
|---|---|---|
| `image.repository`, `image.tag` | `ghcr.io/vizentro-labs/provost`, the chart `appVersion` | Container image |
| `topology` | `all` | `all`: one Deployment runs the API and workers. `split`: separate API and worker Deployments |
| `api.replicas` | `2` | API pods (with `topology: all`, these also run the workers) |
| `api.autoscaling.enabled` | `false` | Horizontal autoscaling on CPU |
| `worker.replicas` | `1` | Worker pods, with `topology: split` only |
| `database.url` | empty | Database address, stored in a Secret the chart creates |
| `database.existingSecret` | empty | Your own Secret holding the database address (recommended) |
| `postgresql.enabled` | `false` | Bundled single PostgreSQL, for evaluation only |
| `config.PUBLIC_URL` | empty | The address people open. Needed for single sign-on, MCP sign-in and links in email |
| `config.TRUST_PROXY` | unset | `"true"` only behind exactly one trusted proxy or ingress |
| `secrets.SECRET_KEY` | empty | 24 characters or more. Encrypts stored sign-in and notification secrets |
| `secrets.LICENCE` | unset | Licence key for paid features. Optional: an admin can install it in the console instead |
| `existingSecret` | empty | Your own Secret with `PROVOST_*` keys, instead of `secrets:` |
| `ingress.enabled` | `false` | Create an Ingress for `ingress.host` |
| `migrations.mode` | `auto` | `auto`: each pod migrates at start, under a database lock. `hook`: a Job migrates before install and upgrade; needs `database.existingSecret` |
| `bootstrap.enabled` | `false` | A Job creates the first admin (`bootstrap.email`) once |

[`values.yaml`](values.yaml) has the rest, with comments.

## Notes

- Pods run as a non-root user with a read-only filesystem.
- `/metrics` has no authentication, and the ingress routes every path. Block `/metrics` at the ingress or proxy if the ingress is public.
- Attachments and imports go through the ingress. Raise its body size limit if you allow large files (see the production example).
