# Core Concepts: Projects, Images & Containers

New to Meghify or to Docker? Start here. This page explains, in order, what
a **Project**, **Environment**, **Application**, **Image**, **Container** and
**Volume** are, when each one is created, and when it goes away.

> [!NOTE]
> **The one-minute model**
>
> - **Project** = a folder for organizing your work. Creating one starts
>   nothing.
> - **Application** = one app's settings (repository, branch, build pack).
>   Creating one also starts nothing.
> - **Deploy** = Meghify builds an **Image** from your code, then starts a
>   **Container** from that image. *Now* your website is live.
> - Think: **Image = sealed installer package · Container = the installed,
>   running program.**

```mermaid
flowchart TD
    P["Project<br/>(just organization)"] --> E["Environment<br/>(staging / production / …)"]
    E --> A["Application<br/>(repo + settings)"]
    E --> DB["Database"]
    E --> SV["Compose stack"]
    A -->|"Deploy"| IMG["Image<br/>meghify.local/orchid-oaks:a0047256-…"]
    IMG -->|"run"| CT["Container<br/>(the live app)"]
    CT -->|"reads/writes"| VOL[("Volume<br/>(data that survives)")]
    DB --> VOL
```

---

## The hierarchy

| Object | What it is | Created when | Removed when |
|---|---|---|---|
| **Project** | A folder grouping related work | You click *New project* | You delete it (its contents go with it) |
| **Environment** | A workspace inside a project (e.g. `staging`, `production`), holding that stage's apps, databases and stacks | You add one to a project | You delete it |
| **Application** | One deployable app: Git repo/branch or image ref, build pack, port, domains, variables | You create it in an environment | You delete it (teardown removes its container; volumes per your choices there) |
| **Database** | A managed database (Postgres, MySQL, …) with its own container and a data volume | You create it | You delete it |
| **Compose stack** (Services) | A whole `docker-compose` definition = several containers that belong together | You create it with a compose file | You delete it |
| **Server (Node)** | A machine with Docker where containers actually run — usually the server hosting the panel itself | Registered/built-in | — |

Creating a project, environment or application **starts nothing**. No image
is built and no container runs until you deploy (applications) — databases
start their container when created, because there is nothing to build.

> [!WARNING]
> **Two different "environments"!** A Meghify **Environment** is an
> organizational workspace inside a project. **Environment variables** are
> `KEY=VALUE` settings (secrets, database URLs, …) attached to an app or
> database. Same word, unrelated things.

---

## Image vs Container — the core idea

| | **Image** | **Container** |
|---|---|---|
| Analogy | A sealed installer package (like a `.exe` you downloaded) | The installed program, running |
| Contents | Your code + runtime (Node/Python/…) + dependencies, frozen into layers | A live process, plus a thin writable top layer |
| Created by | **Building** (deploy, or pulling a base image) | **Running** an image (`docker run` under the hood) |
| Running? | No — it just sits in storage | Yes — this is what serves your website |
| Lifetime | Until cleanup/retention removes it | Until stopped and removed (next deploy replaces it) |
| Copies | One image can start **many containers** over its life | Each container belongs to exactly one image |

Three consequences worth internalizing:

1. **Every deploy makes a new image.** Each build is tagged fresh
   (`meghify.local/orchid-oaks:a0047256-1796815018` = app-name :
   short-app-id − build timestamp), so versions never overwrite each other.
2. **Every deploy also makes a new container.** The new container starts,
   proves healthy, and only then is the old container retired and removed.
   The domain never points at a half-deployed app
   (see [Every release is confirmed](deployments.md#every-release-is-confirmed)).
3. **A container's own writes are temporary.** Files changed inside a
   running container vanish when the container is removed — *unless* they
   live on a **volume** (below). Images never change after the build.

---

## Lifecycle: from empty project to running app

```text
Create project ──► Create application ──► DEPLOY ──► Running
   (nothing runs)     (still nothing)      │            │
                                          ▼            ▼
                                  build IMAGE     start CONTAINER
                                          │            │
                        redeploy ──► new IMAGE ──► new CONTAINER ──► old container removed
                        stop     ──► container stopped (image + data stay)
                        delete   ──► container removed; image via cleanup/teardown
```

Step by step, using a typical Node app:

1. **You create the project and application.** Meghify stores settings only.
   Status: *Idle*. Nothing is built, nothing is running.
2. **You press Deploy.** Inside the isolated build
   [sandbox](deployments.md#the-build-sandbox), Meghify clones the repo and
   builds an **image** (Railpack/Nixpacks/Dockerfile — see
   [Build packs](deployments.md#build-packs)). The image is transferred to
   the host engine.
3. **Meghify starts a container from that image**, health-checks it, points
   your domains at it, and retires the previous container. Your site is live.
4. **You deploy again.** A *new* image (new timestamp tag) and a *new*
   container are created; the old container is removed. The old image stays
   until retention (`IMAGE_KEEP`, default 1) sweeps it — which is why the
   panel's **Cleanup** page may show older images as **Unused**: unused =
   no running container was created from them anymore.
5. **You stop the app.** The container stops; image and data volumes remain
   untouched. Start again, or deploy a fresh version, whenever ready.
6. **You delete the app.** Its container is removed; teardown handles its
   images/volumes per the options shown there.

> [!TIP]
> **"Active" vs "Unused" on the Cleanup page** is exactly this lifecycle:
> *Active* = a running container was created from that image right now
> (protected from deletion). *Unused* = a leftover build artifact (or a
> foreign base image) nothing running depends on — safe to select and
> remove. See [Resource usage](resource-usage.md) for average sizes.

---

## Volumes: where data survives

Containers are disposable; **volumes are forever** (until you delete them).
A volume is a folder managed by Docker that a container mounts, so data
written there survives container replacement:

- **Databases** keep all their data in a volume — recreating the database
  container never loses data.
- **Applications** can mount persistent storage for uploads, files, etc.
  (see [Persistent storage](deployments.md#storage-images-build-cache-and-cleanup)).

Rule of thumb: if losing it on redeploy would hurt, it belongs on a volume.

---

## The build-time crew (temporary containers)

During a deploy you may notice extra containers that come and go. They are
staff, not your app:

| Actor | Job | Lifetime |
|---|---|---|
| **Build helper** | Runs git clone + buildpack CLIs for one deployment; carries that deploy's credentials | One deploy, then removed |
| **Build sandbox** | An isolated Docker-in-Docker daemon with CPU/RAM caps, so builds can't starve the server | Started on demand, stopped after 15 min idle; its storage (`meghify-build-cache` volume) persists as build cache |
| **BuildKit builder** (`meghify-railpack`) | Executes Railpack frontend builds inside the sandbox | Persists in the sandbox for warm-cache rebuilds; cache bounded by `BUILD_CACHE_KEEP` |

Details: [The build sandbox](deployments.md#the-build-sandbox),
[The build helper container](deployments.md#the-build-helper-container),
[Railpack builds](railpack.md).

---

### Docker-in-Docker (DinD): the `docker:29-dind` image

docker:29-dind hi sandbox image hai

#### DinD matlab kya?
DinD = Docker-in-Docker. Matlab ek container ke andar doosra Docker engine chal raha hai.

Meghify ka build sandbox ek container hai jo docker:29-dind image se banta hai. Us container ke andar apna alag dockerd (Docker engine) chalta hai — isiliye use sandbox kehte hain. Aapke builds (npm install, next build, Railpack builder) isi sandbox ke andar hote hain, host par nahi. Isse fayda:

- Koi bhi build (chahe kitna hi bhari/uda hua ho) panel aur dusri apps ko slow nahi kar sakta — sandbox par RAM/CPU cap laga hai.
- Build ke andar jo containers bante hain (jaise Railpack builder), wo host engine ko touch hi nahi karte — production bilkul safe rehta hai.

#### Wo 441 MB wali image kya hai?

Pehli baar jab koi deploy hota hai, Meghify host par docker:29-dind image pull karta hai (441 MB). Usse ek container banta hai jiska naam hai meghify-buildd — yahi aapka sandbox hai. Uske baad:


You may spot a `docker:29-dind` image (~441 MB) on the Cleanup page or the
dashboard storage card. **That is the sandbox image.** *DinD* means
**Docker-in-Docker**: a container that runs its own Docker engine inside
itself. Meghify's build sandbox is exactly that — a privileged container
started from it, running its own `dockerd`, reachable only on the private
build network.

```mermaid
flowchart TD
    subgraph HOST["Host engine (your server)"]
        direction TB
        SBX["Sandbox container<br/>meghify-buildd · from docker:29-dind<br/>its own dockerd inside · CPU/RAM capped"]
        SBX --> BK["BuildKit builder container<br/>(Railpack: meghify-railpack)"]
        BK --> BS["Build-step containers<br/>(npm install, next build, …)"]
    end
    CT["Your app containers<br/>(production — never touched by builds)"]
    HOST -.->|"finished image transferred here"| CT
```

Why nest Docker at all? Builds execute arbitrary repository code with
arbitrary tooling. Inside the sandbox, a runaway or malicious build can
only hurt its capped envelope — the host engine that runs your live apps
is never exposed to it, and the sandbox's CPU/RAM ceilings guarantee the
panel and production containers keep their share (see
[Resource usage](resource-usage.md)).

| Question | Answer |
|---|---|
| Where does the image come from? | Pulled once from Docker Hub on first use (`BUILD_SANDBOX_IMAGE`, default `docker:29-dind`); change the env var + restart the panel to pin a different version |
| When is it "Active" on Cleanup? | While the sandbox container runs (during builds) |
| When is it "Unused"? | Between builds the sandbox container is stopped (idle sweep, default 15 min) — the image sits on disk costing **0 RAM**, badged *Stopped container* |
| Can I delete it? | The engine refuses while the sandbox container exists, even stopped. If both were removed, the next deploy simply pulls it again (~441 MB) — automatic retention never sweeps it, as it is not a panel-built app image |
| What if sandbox is off? | With `BUILD_SANDBOX=off` builds run on the host engine directly and the image is never used; deleting it then is harmless but pointless |

Implementation detail (daemon flags, private network, limits formula) lives
in [The build sandbox](deployments.md#the-build-sandbox).

---

## How traffic reaches your container

Your domain does not point at the container directly. Meghify's reverse
proxy (Traefik) terminates TLS and forwards requests to the container's
**internal port**. That is why applications ask for a port (e.g. `3000`
for Next.js) even before any domain exists — see
[Domains](deployments.md#domains) and
[The reverse proxy](deployments.md#the-reverse-proxy).

```mermaid
flowchart LR
    U["Browser"] -->|"https://orchidoaks.com"| PX["Reverse proxy<br/>(Traefik)"]
    PX -->|"→ container port 3000"| CT["App container<br/>(from latest image)"]
    CT --> VOL[("Volume<br/>(uploads, data)")]
```

---

## Where do I see what?

| You want to see… | Go to… |
|---|---|
| Projects, environments, apps overview | **Projects** |
| One app's settings, domains, logs, running image tag | The application page |
| Live RAM/CPU/disk + per-container usage | **Resources** |
| Images: active vs unused, select & delete | **Cleanup** |
| Automatic cleanup schedule & history | **Cleanup** (automatic panel) or Servers → Docker cleanup |
| All containers on a server | **Servers** → the server |
| What is scheduled / running in the background | **Job queue** |

---

## Frequently asked questions

**Does creating a project or application start a container?**
No. Both are just records/settings. Containers appear only when something
runs: an application deploys, a database is created, a stack is deployed.

**Does one image produce one container?**
No — one image can produce many containers over time (restarts, redeploys
from the same tag, scale-out in other systems). In Meghify's rolling
release, each deploy creates exactly one new container from the new image
and removes the previous one.

**Why are there several images for one app?**
Every deploy stamps a new tag. Retention keeps the newest `IMAGE_KEEP`
images (default 1) plus whatever a running container uses; older ones are
swept after releases and by scheduled cleanup. Anything left over shows
as **Unused** on the Cleanup page until you (or the schedule) remove it.

**If I delete a container, is my data gone?**
Only the container's temporary writable layer. Data on volumes — databases
above all — survives container removal and redeploys. Deleting the
volume itself is the destructive act, which is why volume removal is an
explicit opt-in in cleanup options.

**Can an Active image be deleted from Cleanup?**
No — its checkbox is disabled, and the server refuses removal of any image
a running container was created from, even from a stale page.

**What is `meghify.local`?**
The default "registry" name for images Meghify builds on this server
(`meghify.local/<app>:<stamp>`). It is not a real registry you can pull
from elsewhere; it is the local tag namespace for panel-built images.
With a custom registry configured, images are tagged under that instead.

---

## See also

- [Deployments](deployments.md) — pipeline, sandbox, build packs, cleanup internals
- [Railpack builds](railpack.md) — how auto-detected builds work, stage by stage
- [Resource usage](resource-usage.md) — RAM/CPU/storage per component and optimizations
- [Resource guard](resource-guard.md) — protection against runaway workloads
