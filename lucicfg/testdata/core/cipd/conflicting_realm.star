luci.project(name = "proj")

luci.realm(name = "realm1")
luci.realm(name = "realm2")

luci.cipd_prefix(prefix = "some/prefix", realm = "realm1")
luci.cipd_prefix(prefix = "some/prefix/", realm = "realm2")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/conflicting_realm.star: in <toplevel>
#   ...
# Error: luci.cipd_prefix("some/prefix") is associated with multiple realms: realm1, realm2
