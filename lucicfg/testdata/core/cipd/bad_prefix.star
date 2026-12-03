luci.project(name = "proj")

luci.cipd_prefix(prefix = "a/../b")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/bad_prefix.star: in <toplevel>
#   ...
# Error: bad "prefix": "a/../b": dots-only path components are forbidden
