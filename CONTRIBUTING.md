# Contributing to Provost

Thank you for helping. Two rules protect everyone, including you:

1. **Sign the CLA once.** Read `CLA.md`; on your first pull request comment
   `I have read the Provost CLA and I agree to it.` We cannot merge code without it.
2. **Only submit what you have the right to.** Do not paste code from other projects unless
   its licence allows it and you say so in the pull request. Tell us if an AI tool wrote
   a substantial part.

Where your code ends up: everything outside `ee/` is AGPL-3.0; `ee/` is the proprietary
Provost Enterprise Licence. Contributions to `ee/` are welcome, but you are giving Provost the
right to sell them (see `CLA.md`, section 2).

Security problems: do not open a public issue. Email support@vizentro.com.

## Branches and pull requests

- `main` is the only long-lived branch and should always be releasable. Do not push to it directly.
- Branch from `main` and keep the branch short-lived. Name it `feat/…`, `fix/…`, `docs/…` or `chore/…`.
- Open a pull request into `main`. It needs one approval, and passing checks where the repository has them.
- Pull requests are squash-merged, and the branch is deleted after merging.
- The approval must come from a code owner (see `.github/CODEOWNERS`).
- Repository admins may merge their own pull request without that approval. Wait for the checks to pass first.
- Releases are tags on `main` named `vX.Y.Z`; pushing one publishes the container image.
