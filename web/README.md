# code-mode — frontend

Interface du POC « Code Mode » : un agent conversationnel dont les réponses
sont produites par du code exécuté côté serveur.

## Stack

React 18 + TypeScript strict + Vite, TanStack Query v5 (REST), react-markdown
(+ remark-gfm, rehype-highlight), react-router-dom v7. CSS maison, thème
sombre.

## Démarrage

```bash
cd web
npm install
npm run dev
# → http://localhost:5173
```

L'API est attendue sur `http://localhost:8180` par défaut. Pour la changer :

```bash
VITE_API_BASE_URL=http://localhost:8180 npm run dev
```

## Scripts

- `npm run dev` — serveur de dev Vite (port 5173, strictPort)
- `npm run build` — `tsc -b && vite build`
- `npm run preview` — prévisualisation du build

## Endpoints consommés

| Endpoint | État |
| --- | --- |
| `GET/POST/DELETE /api/conversations` | réel |
| `GET /api/tools`, `GET /api/tools/describe` | réel (état « indisponible » tant que 404) |
| `POST /api/conversations/:id/messages` (SSE) | réel + repli démo tant que non livré |
| `GET /api/conversations/:id/messages` | réel (bannière si non livré) |
| `POST /api/approvals/:id` | réel (résolution locale en mode démo) |

## Mode démo

Tant que l'endpoint SSE du chat renvoie 404/501, une réponse non-SSE ou est
injoignable, chaque tour est rejoué par un scénario local (`src/mocks/scenario.ts`)
typé avec les mêmes événements que le vrai flux. La bascule est automatique :
première tentative réelle, puis rejeu. Recharger la page pour re-sonder
l'endpoint réel. Un badge « mode démo » apparaît dans l'en-tête du fil.
