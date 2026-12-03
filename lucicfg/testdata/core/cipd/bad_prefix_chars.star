luci.project(name = "proj")

luci.cipd_prefix(prefix = "/leading")

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/bad_prefix_chars.star: in <toplevel>
#   ...
# Error: bad "prefix": "/leading" should match "^([a-z0-9_\\-\\.]+/)*[a-z0-9_\\-\\.]+$"
