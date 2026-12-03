# Copyright 2026 The LUCI Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Defines luci.cipd_prefix(...) rule."""

load("@stdlib//internal/graph.star", "graph")
load("@stdlib//internal/lucicfg.star", "lucicfg")
load("@stdlib//internal/validate.star", "validate")
load("@stdlib//internal/luci/common.star", "keys", "kinds")

def _cipd_prefix(
        ctx,  # @unused
        prefix = None,
        *,
        realm = None,
        bindings = None):
    """Defines configuration for a CIPD package prefix.

    This configuration only takes effect if this project is assigned ownership
    over this prefix in the global CIPD configuration.

    This can be used multiple times for the same prefix, and its effects are
    cumulative. If `realm` is not given in any invocation for the given prefix,
    the bindings will apply to the 'gen/cipd/<prefix>' realm (or 'gen/cipd' for
    the root prefix). If neither `realm` nor `bindings` is given in any
    invocation for a prefix, it is a no-op and inherits its nearest configured
    ancestor prefix.

    All bindings are accumulated either into the generated realm, or the
    assigned realm.

    Args:
      ctx: the implicit rule context, see lucicfg.rule(...).
      prefix: the CIPD package prefix to apply to. If this is "" or "/", then
        this configuration effectively applies to the root package (but as
        always, the CIPD service will only apply this configuration to prefixes
        actually owned by this project).
      realm: a declared realm (string name or luci.realm(...)/luci.bucket(...)
        keyset) to associate with this prefix. It's invalid to associate more
        than one realm with the same prefix. If no realm is explicitly
        associated with this prefix (and at least one binding is present), this
        will generate one called `gen/cipd/<prefix>` (or `gen/cipd` for root).
      bindings: CIPD-related bindings ('role/cipd.*' or 'customRole/*' roles
        containing only 'cipd.*' permissions and extending only 'role/cipd.*'
        or other CIPD-only 'customRole/*' roles).
    """
    prefix = validate.string("prefix", prefix, allow_empty = True).removesuffix("/")
    if prefix:
        validate.string("prefix", prefix, regexp = r"^([a-z0-9_\-\.]+/)*[a-z0-9_\-\.]+$")
        for seg in prefix.split("/"):
            if not seg.strip("."):
                fail('bad "prefix": %r: dots-only path components are forbidden' % (prefix,))

    prefix_key = keys.cipd_prefix(prefix)
    graph.add_node(prefix_key, props = {
        "prefix": prefix,
    }, idempotent = True)
    graph.add_edge(keys.project(), prefix_key)

    if realm != None:
        realm_key = keys.realm(realm)
        if realm_key.id == "gen/cipd" or realm_key.id.startswith("gen/cipd/"):
            fail('bad "realm": %r is reserved for generated CIPD realms; omit "realm" to use the generated realm' % (realm_key.id,))
        graph.add_edge(prefix_key, realm_key)

    for b in validate.list("bindings", bindings):
        if graph.is_keyset(b) and b.has(kinds.BINDING):
            graph.add_edge(prefix_key, b.get(kinds.BINDING))
        else:
            fail('bad "bindings": %s is not a luci.binding(...)' % (b,))

    return graph.keyset(prefix_key)

cipd_prefix = lucicfg.rule(impl = _cipd_prefix)
