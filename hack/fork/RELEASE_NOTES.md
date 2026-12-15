Unofficial build of [Terramate](https://github.com/terramate-io/terramate) v0.17.4, not made or supported by Terramate GmbH.

It adds stack ids that bundles can set and read:

```hcl
define bundle stack "network" {
  metadata {
    path = "/stacks/${bundle.environment.id}/network"
    id   = "${bundle.environment.id}-network"
  }
}

# elsewhere in the same bundle, e.g. for from_stack_id
bundle.stacks.network.id

# from another bundle or environment
tm_bundle("class", "alias", "env").stacks.network.id
```

- The id of an existing stack is never changed. `terramate generate` fails if the bundle declares another one.
- `terramate generate` fails before it creates any stack if an id is already in use.
- Without `metadata.id`, stacks get a UUID as before.

`terramate version` prints `0.17.4+stackid.1`, which satisfies constraints such as `>= 0.17.0, < 0.18.0`. Official releases reject the new `id` attribute.

The source is the tagged commit, under MPL-2.0.
