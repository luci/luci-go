luci.project(name = "proj")

luci.cipd_prefix(prefix = "a", realm = "missing_realm")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/undeclared_realm.star: in <toplevel>
#   ...
# Error: luci.cipd_prefix("a") refers to undefined luci.realm("missing_realm")
