luci.project(name = "proj")

# A cipd_prefix with neither realm nor bindings is a no-op and produces neither
# cipd.cfg nor a generated realm.
luci.cipd_prefix(prefix = "only/empty")

# Expect configs:
#
# === project.cfg
# name: "proj"
# ===
#
# === realms.cfg
# realms {
#   name: "@root"
# }
# ===
