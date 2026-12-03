luci.project(name = "proj")

# Intentionally name child ("a_transitive_bad") alphabetically before parent
# ("z_bad_perm") to exercise topological ordering in custom role validation.
luci.custom_role(
    name = "customRole/z_bad_perm",
    permissions = ["cipd.packages.writeInstance", "buildbucket.builds.get"],
)

luci.custom_role(
    name = "customRole/bad_extends",
    extends = ["role/buildbucket.reader"],
)

luci.custom_role(
    name = "customRole/a_transitive_bad",
    extends = ["customRole/z_bad_perm"],
    permissions = ["cipd.packages.listInstances"],
)

luci.cipd_prefix(
    prefix = "p1",
    bindings = [
        luci.binding(
            roles = "role/buildbucket.reader",
            groups = "g",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "p2",
    bindings = [
        luci.binding(
            roles = "customRole/bad_extends",
            groups = "g",
        ),
    ],
)

luci.cipd_prefix(
    prefix = "p3",
    bindings = [
        luci.binding(
            roles = "customRole/a_transitive_bad",
            groups = "g",
        ),
    ],
)

# Expect errors like:
#
# Traceback (most recent call last):
#   //cipd/bad_role.star: in <toplevel>
#   ...
# Error: bad role "role/buildbucket.reader" in luci.cipd_prefix("p1"): only "role/cipd.*" predefined roles are allowed
#
# Traceback (most recent call last):
#   //cipd/bad_role.star: in <toplevel>
#   ...
# Error: bad custom role "customRole/bad_extends" in luci.cipd_prefix("p2"): extends non-cipd role "role/buildbucket.reader"
#
# Traceback (most recent call last):
#   //cipd/bad_role.star: in <toplevel>
#   ...
# Error: bad custom role "customRole/a_transitive_bad" in luci.cipd_prefix("p3"): extends "customRole/z_bad_perm" which has non-cipd permission "buildbucket.builds.get"
