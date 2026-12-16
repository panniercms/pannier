# 51. The product is called Pannier

Status: Accepted, 2026-12-15 (the owner's decision). Completes
[ADR 0013](0013-name-in-one-place.md).

## Context

The product was built under the working name "Galley". An open-source content
management system called Galley CMS already exists, at galleycms.com, and its
maker, Fiction Tribe, publishes a trademark notice for the name. Two open-source
CMSs with one name would confuse people looking for either, and keeping the name
would risk a dispute after the first release. Nothing has been released and no
one else runs this code yet, so this is the cheapest moment to change it.

## Decision

The product is called **Pannier**. Every name derived from the old one changes,
in one change:

| Old | New |
| --- | --- |
| Go module `github.com/galley-dev/galley` | `github.com/panniercms/pannier` |
| root package `galley` (`galley.go`, `galley.Config`…) | package `pannier` (`pannier.go`, `pannier.Config`…) |
| commands `galley:migrate`, `galley:user`… | `pannier:migrate`, `pannier:user`… |
| `cmd/galley-new` | `cmd/pannier-new` |
| environment variables `GALLEY_*` | `PANNIER_*` |
| tables `galley_*` (`brand.TablePrefix`) | `pannier_*`, in the existing migrations |
| API token prefix `galley_1_`, preview token prefix `galley_pv1_` | `pannier_1_`, `pannier_pv1_` |
| cookies, browser storage keys, webhook headers (`Galley-Event`…), view and asset namespaces, route names, OpenAPI extensions (`x-galley-*`) | the same with `pannier` |
| prose, the admin and its 14 catalogues, the starters | "Pannier" (never translated) |
| image, binary, Compose, CI and PostgreSQL test names | `pannier` |

There are **no compatibility shims**: no fallback to `GALLEY_*` variables, no
migration that renames existing tables, no old command aliases. Nothing has
shipped, so there is no install to carry forward; development databases are made
again.

The code lives in the GitHub organisation **panniercms**, so the module path is
`github.com/panniercms/pannier`. There is no vanity import path (such as
`panniercms.com/pannier`): it would tie every import to a domain, and a domain
that lapses can be taken over by someone else, who could then serve their own
code under the module's name. The project's site is **panniercms.com**.

## Consequences

- The module path, the table prefix and the token prefix are now stored or
  published names; changing them again after the first release would need
  migrations and compatibility code, so the name is final.
- The kickoff brief the project started from, written under the old name, is not
  part of the repository.
- Secret scanners that learn the token format should be given `pannier_1_`.
