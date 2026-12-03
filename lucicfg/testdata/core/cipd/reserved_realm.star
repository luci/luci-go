luci.project(name = "proj")

luci.cipd_prefix(prefix = "a", realm = "gen/cipd/foo")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/reserved_realm.star: in <toplevel>
#   ...
# Error: bad "realm": "gen/cipd/foo" is reserved for generated CIPD realms; omit "realm" to use the generated realm
