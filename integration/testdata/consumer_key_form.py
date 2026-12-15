"""Drive the Workspace grant editor with the embedded two-project examples."""

from datetime import datetime, timedelta, timezone

from playwright.sync_api import expect


def tab_to(page, target):
    expect(target).to_be_visible()
    for _ in range(90):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the expected control")


def type_value(page, target, value):
    tab_to(page, target)
    page.keyboard.press("ControlOrMeta+A")
    page.keyboard.insert_text(value)


def configure_grants(page, form, example, projects):
    # Both browser contexts use UTC. Bind fixture placeholders to this isolated run.
    expires = (datetime.now(timezone.utc) + timedelta(days=7)).strftime("%Y-%m-%dT%H:%M")
    example["expiresAt"] = expires + ":00.000Z"
    expiry = form.locator('input[name="expiresAt"]')
    tab_to(page, expiry)
    expiry.fill(expires)
    for grant, project in zip(example["grants"], projects, strict=True):
        grant["projectId"] = project
        group = form.get_by_role("group", name=project)
        allow = group.get_by_role("checkbox", name="允許存取")
        tab_to(page, allow)
        page.keyboard.press("Space")
        expect(allow).to_be_checked()
        tab_to(page, group.get_by_text("進階授權", exact=True))
        page.keyboard.press("Enter")
        for action, label in (("discover", "探索"), ("invoke", "呼叫"), ("read", "讀取"),
                              ("resume", "續行"), ("cancel", "取消任務")):
            if action not in grant["actions"]:
                tab_to(page, group.get_by_role("checkbox", name=label, exact=True))
                page.keyboard.press("Space")
        type_value(page, group.get_by_role("textbox", name="發布別名"), ", ".join(grant["targets"]))
