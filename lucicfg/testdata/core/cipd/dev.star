luci.project(
    name = "proj",
    dev = True,
)

luci.cipd_prefix(
    prefix = "infra/tools",
    bindings = [
        luci.binding(
            roles = "role/cipd.reader",
            groups = "readers",
        ),
    ],
)

# Expect configs:
#
# === cipd-dev.cfg
# prefixes {
#   path: "infra/tools"
#   realm: "gen/cipd/infra/tools"
# }
# ===
#
# === project.cfg
# name: "proj"
# ===
#
# === realms-dev.cfg
# realms {
#   name: "@root"
# }
# realms {
#   name: "gen/cipd/infra/tools"
#   bindings {
#     role: "role/cipd.reader"
#     principals: "group:readers"
#   }
# }
# ===
