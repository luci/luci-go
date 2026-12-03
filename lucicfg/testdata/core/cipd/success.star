luci.project(
    name = "proj",
    buildbucket = "cr-buildbucket.appspot.com",
    enforce_realms_in = ["cr-buildbucket"],
)

# Root prefix ("" and "/" normalize to "" and coalesce on gen/cipd).
luci.cipd_prefix(
    prefix = "",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "root-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "/",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            users = "root-writer@example.com",
        ),
    ],
)

# Generated hierarchy with multi-level gap ("a" -> "a/b/c") and '-' in segment
# names ("a-b" must extend root "gen/cipd", not "gen/cipd/a").
luci.cipd_prefix(
    prefix = "a/",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "a-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "a",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            groups = "a-writers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "a/b/c",
    bindings = [
        luci.binding(
            roles = "role/cipd.owner",
            users = "abc-owner@example.com",
        ),
    ],
)

# Empty prefix (neither realm nor bindings) is a no-op; descendants skip over
# it and extend the nearest non-empty configured ancestor ("gen/cipd/a").
luci.cipd_prefix(prefix = "a/empty")

luci.cipd_prefix(
    prefix = "a/empty/sub",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "empty-sub-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "a-b",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "ab-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "a-b/d",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            groups = "abd-writers",
            conditions = [
                luci.restrict_attribute("cipd.package.refName", ["latest"]),
            ],
        ),
    ],
)

# Explicit realm (with enforce_in) on a child of "a": does NOT auto-extend
# "gen/cipd/a" and does not collide with enforce_in on the realm declaration.
luci.realm(
    name = "explicit_realm",
    enforce_in = ["cr-buildbucket"],
)

luci.cipd_prefix(
    prefix = "a/explicit",
    realm = "explicit_realm",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "explicit-readers",
        ),
    ],
)

# Generated child under explicit parent prefix: extends "explicit_realm".
luci.cipd_prefix(
    prefix = "a/explicit/sub",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            groups = "explicit-sub-writers",
        ),
    ],
)

# Child prefix explicitly using the same realm as its nearest ancestor: omitted
# from cipd.cfg, but bindings are still added to the realm.
luci.cipd_prefix(
    prefix = "a/explicit/deep/same_realm",
    realm = "explicit_realm",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "explicit-same-realm-readers",
        ),
    ],
)

# Explicit "@root" realm (with enforce_realms_in on luci.project) and a
# generated child prefix (whose `extends` must omit "@root").
luci.cipd_prefix(
    prefix = "at_root",
    realm = "@root",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "at-root-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "at_root/sub",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            groups = "at-root-sub-writers",
        ),
    ],
)

# Overriding generated realm with explicit realm across multiple declarations
# (before and after realm assignment, plus duplicate identical realm assignment).
luci.realm(
    name = "shared_realm",
    bindings = [
        luci.binding(
            roles = "role/buildbucket.reader",
            groups = "bb-readers",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "overridden/pkg",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            users = "u1@example.com",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "overridden/pkg",
    realm = "shared_realm",
    bindings = [
        luci.binding(
            roles = "role/cipd.writer",
            users = "u2@example.com",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "overridden/pkg/",
    realm = "shared_realm",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            users = "u3@example.com",
        ),
    ],
)

# Using a keyset (e.g. from luci.bucket) as realm, and custom CIPD roles.
bucket = luci.bucket(name = "ci")

base_role = luci.custom_role(
    name = "customRole/cipd.base",
    extends = ["role/cipd.reader"],
    permissions = ["cipd.packages.listInstances"],
)

derived_role = luci.custom_role(
    name = "customRole/cipd.derived",
    extends = [base_role],
    permissions = ["cipd.packages.writeInstance"],
)

luci.cipd_prefix(
    prefix = "infra/tools",
    realm = bucket,
    bindings = [
        luci.binding(
            roles = [derived_role, "customRole/cipd.base"],
            groups = "infra-packagers",
        ),
    ],
)

# Prefix > 391 chars is allowed when an explicit realm <= 400 chars is provided.
luci.cipd_prefix(
    prefix = "z/" + "z" * 390,
    realm = "shared_realm",
)

# Expect configs:
#
# === cipd.cfg
# prefixes {
#   path: "/"
#   realm: "gen/cipd"
# }
# prefixes {
#   path: "a"
#   realm: "gen/cipd/a"
# }
# prefixes {
#   path: "a/b/c"
#   realm: "gen/cipd/a/b/c"
# }
# prefixes {
#   path: "a/empty/sub"
#   realm: "gen/cipd/a/empty/sub"
# }
# prefixes {
#   path: "a/explicit"
#   realm: "explicit_realm"
# }
# prefixes {
#   path: "a/explicit/sub"
#   realm: "gen/cipd/a/explicit/sub"
# }
# prefixes {
#   path: "a-b"
#   realm: "gen/cipd/a-b"
# }
# prefixes {
#   path: "a-b/d"
#   realm: "gen/cipd/a-b/d"
# }
# prefixes {
#   path: "at_root"
#   realm: "@root"
# }
# prefixes {
#   path: "at_root/sub"
#   realm: "gen/cipd/at_root/sub"
# }
# prefixes {
#   path: "infra/tools"
#   realm: "ci"
# }
# prefixes {
#   path: "overridden/pkg"
#   realm: "shared_realm"
# }
# prefixes {
#   path: "z/zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"
#   realm: "shared_realm"
# }
# ===
#
# === cr-buildbucket.cfg
# buckets {
#   name: "ci"
# }
# ===
#
# === project.cfg
# name: "proj"
# ===
#
# === realms.cfg
# realms {
#   name: "@root"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:at-root-readers"
#   }
#   enforce_in_service: "cr-buildbucket"
# }
# realms {
#   name: "ci"
#   bindings {
#     role: "customRole/cipd.base"
#     principals: "group:infra-packagers"
#   }
#   bindings {
#     role: "customRole/cipd.derived"
#     principals: "group:infra-packagers"
#   }
# }
# realms {
#   name: "explicit_realm"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:explicit-readers"
#     principals: "group:explicit-same-realm-readers"
#   }
#   enforce_in_service: "cr-buildbucket"
# }
# realms {
#   name: "gen/cipd"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:root-readers"
#   }
#   bindings {
#     role: "role/cipd.writer"
#     principals: "user:root-writer@example.com"
#   }
# }
# realms {
#   name: "gen/cipd/a"
#   extends: "gen/cipd"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:a-readers"
#   }
#   bindings {
#     role: "role/cipd.writer"
#     principals: "group:a-writers"
#   }
# }
# realms {
#   name: "gen/cipd/a-b"
#   extends: "gen/cipd"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:ab-readers"
#   }
# }
# realms {
#   name: "gen/cipd/a-b/d"
#   extends: "gen/cipd/a-b"
#   bindings {
#     role: "role/cipd.writer"
#     principals: "group:abd-writers"
#     conditions {
#       restrict {
#         attribute: "cipd.package.refName"
#         values: "latest"
#       }
#     }
#   }
# }
# realms {
#   name: "gen/cipd/a/b/c"
#   extends: "gen/cipd/a"
#   bindings {
#     role: "role/cipd.owner"
#     principals: "user:abc-owner@example.com"
#   }
# }
# realms {
#   name: "gen/cipd/a/empty/sub"
#   extends: "gen/cipd/a"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:empty-sub-readers"
#   }
# }
# realms {
#   name: "gen/cipd/a/explicit/sub"
#   extends: "explicit_realm"
#   bindings {
#     role: "role/cipd.writer"
#     principals: "group:explicit-sub-writers"
#   }
# }
# realms {
#   name: "gen/cipd/at_root/sub"
#   bindings {
#     role: "role/cipd.writer"
#     principals: "group:at-root-sub-writers"
#   }
# }
# realms {
#   name: "shared_realm"
#   bindings {
#     role: "role/buildbucket.reader"
#     principals: "group:bb-readers"
#   }
#   bindings {
#     role: "role/cipd.reader"
#     principals: "user:u1@example.com"
#     principals: "user:u3@example.com"
#   }
#   bindings {
#     role: "role/cipd.writer"
#     principals: "user:u2@example.com"
#   }
# }
# custom_roles {
#   name: "customRole/cipd.base"
#   extends: "role/cipd.reader"
#   permissions: "cipd.packages.listInstances"
# }
# custom_roles {
#   name: "customRole/cipd.derived"
#   extends: "customRole/cipd.base"
#   permissions: "cipd.packages.writeInstance"
# }
# ===
