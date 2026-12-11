# Priority Scoring Rules Admin Panel E2E Recipe

## Goal
Verify that FLOPs leads can view, create, edit, and delete priority scoring rules targeting basic device attributes using AIP-160 filters and point weights against a live local backend and database.

## Prerequisites
- Local Postgres running on port `5432` with migrations applied (`make run-db` in `infra/fleetconsole`).
- Local backend running on port `8800` (`make run-local-db` in `infra/fleetconsole`).
- Vite UI dev server running on port `8080` with `VITE_OVERRIDE_FLEET_CONSOLE_HOST=localhost:8800` in `milo/ui`.
- Chrome running with remote debugging on port `9222` (`DISPLAY=:20` or `--headless=new`).

---

## Step 1: Open ChromeOS Repairs Page & Verify Priority Rules Inline Panel

### Action
Navigate to the ChromeOS repairs dashboard and verify the inline Priority Scoring Rules panel.

```json
[
  {"action": "navigate", "url": "http://localhost:8080/ui/fleet/p/chromeos/repairs", "waitUntil": "none"},
  {"action": "sleep", "duration": "3s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_1_panel_visible.png"}
]
```

### Visual Verification
- [ ] Inspect `/tmp/e2e_priority_rules_1_panel_visible.png`.
- [ ] Verify the inline configuration panel is rendered with title "Priority Scoring Rules" in the left column.
- [ ] Verify active rules from database are rendered (or empty state if no rules exist).
- [ ] Verify `Add rule` button is visible.

---

## Step 2: Add New Draft Rule & Apply

### Action
Click `Add rule`, add a filter chip via the row's `<FilterBar />` (`input[placeholder^="Add rule filter"]` inside `[data-testid^="priority-rule-row-draft-"]`, typing `Pool:DUT_POOL_QUOTA` and pressing `Enter` to commit the chip), set weight (`150`), then click `Apply`.

```json
[
  {"action": "click", "selector": "[data-testid='add-priority-rule-button']"},
  {"action": "sleep", "duration": "1s"},
  {"action": "click", "selector": "[data-testid^='priority-rule-row-draft-'] input[placeholder^='Add rule filter']"},
  {"action": "fill", "selector": "[data-testid^='priority-rule-row-draft-'] input[placeholder^='Add rule filter']", "value": "Pool:DUT_POOL_QUOTA"},
  {"action": "press", "key": "Enter"},
  {"action": "fill", "selector": "[data-testid^='rule-weight-input-draft-']", "value": "150"},
  {"action": "sleep", "duration": "1s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_2_draft_filled.png"},
  {"action": "click", "selector": "[data-testid^='rule-apply-button-draft-']"},
  {"action": "sleep", "duration": "2s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_3_persisted.png"}
]
```

### Visual Verification
- [ ] In `/tmp/e2e_priority_rules_2_draft_filled.png`, verify the new draft row renders a `Pool:DUT_POOL_QUOTA` filter chip, weight `150`, and `Apply` / `Cancel` buttons.
- [ ] In `/tmp/e2e_priority_rules_3_persisted.png`, verify the new rule is persisted in the list as an active rule with a delete icon (`[data-testid^="rule-delete-button-"]`).

---

## Step 3: In-Place Rule Editing (Per-Rule Apply)

### Action
Modify an existing rule's weight (e.g. change to `450`). Notice the per-rule `Apply` and `Cancel` buttons appear only on the edited row.

```json
[
  {"action": "fill", "selector": "[data-testid^='rule-weight-input-']", "value": "450"},
  {"action": "sleep", "duration": "1s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_4_edited.png"},
  {"action": "click", "selector": "[data-testid^='rule-apply-button-']"},
  {"action": "sleep", "duration": "2s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_5_applied.png"}
]
```

### Visual Verification
- [ ] In `/tmp/e2e_priority_rules_4_edited.png`, verify the blue `Apply` button appears specifically on the modified row.
- [ ] In `/tmp/e2e_priority_rules_5_applied.png`, verify the mutation succeeded, the weight shows `450`, and the `Apply` button disappears.

---

## Step 4: Edge Case Verification (Empty Filter Validation)

### Action
Because `<PriorityRuleRow />` uses the chip-based `<FilterBar />` (preventing arbitrary raw syntax), verify client-side validation by adding a draft rule with a weight (`100`) and no filter chips, then clicking `Apply`.

```json
[
  {"action": "click", "selector": "[data-testid='add-priority-rule-button']"},
  {"action": "sleep", "duration": "1s"},
  {"action": "fill", "selector": "[data-testid^='rule-weight-input-draft-']", "value": "100"},
  {"action": "click", "selector": "[data-testid^='rule-apply-button-draft-']"},
  {"action": "sleep", "duration": "1s"},
  {"action": "screenshot", "file": "/tmp/e2e_priority_rules_6_empty_filter_error.png"}
]
```

### Visual Verification
- [ ] Inspect `/tmp/e2e_priority_rules_6_empty_filter_error.png`.
- [ ] Verify the red error alert appears with `"Filter expression cannot be empty"`.

