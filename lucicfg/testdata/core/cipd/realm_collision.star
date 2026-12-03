luci.project(name = "proj")

luci.realm(name = "gen/cipd/some/prefix")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/realm_collision.star: in <toplevel>
#   ...
# Error: bad "name": "gen/cipd/some/prefix" is reserved for generated CIPD realms; use luci.cipd_prefix(...) instead
