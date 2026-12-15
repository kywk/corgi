"""Check the real admin cost page with keyboard input at desktop and mobile widths."""

import os
import sys
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright


def tab_to(page, control):
    for _ in range(60):
        if control.evaluate("(node) => node === document.activeElement"):
            assert control.evaluate("(node) => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise AssertionError("tab order")


def cost_response(response, filters):
    url = urlsplit(response.url)
    query = parse_qs(url.query)
    expected = {"workspace_id": "reports", "project_id": project, **filters}
    return url.path == "/v1/admin/costs" and all(query.get(k) == [v] for k, v in expected.items())


base, project, first, second, original_id, rotated_id = sys.argv[1:]
step = "launch"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            for width in (1440, 390):
                step = f"{width}px open costs"
                page = browser.new_page(viewport={"width": width, "height": 900})
                page.goto(f"{base}/#costs?workspace_id=reports&project_id={project}")
                expect(page.get_by_role("heading", name="成本與預算", exact=True)).to_be_visible()
                summary = page.get_by_role("table", name="期間成本與用量彙總")
                expect(summary.get_by_role("columnheader", name="幣別", exact=True)).to_be_visible()
                group = page.get_by_role("combobox", name="彙總方式")
                submit = page.get_by_role("button", name="查詢", exact=True)
                lineage = page.get_by_role("textbox", name="Key 譜系 ID")

                step = f"{width}px choose grouping with keyboard"
                tab_to(page, group)
                page.keyboard.press("Space")
                page.keyboard.press("ArrowDown")
                page.keyboard.press("Enter")
                expect(group).to_have_value("key_lineage")
                step = f"{width}px submit grouped cost query"
                tab_to(page, submit)
                with page.expect_response(lambda res: cost_response(res, {"group_by": "key_lineage"})) as grouped:
                    page.keyboard.press("Enter")
                assert grouped.value.ok
                step = f"{width}px render grouped totals"
                expect(summary.get_by_role("columnheader", name="Key 譜系／幣別")).to_be_visible()
                first_link = summary.get_by_role("link", name=first, exact=True)
                expect(first_link).to_be_visible()
                expect(summary.get_by_role("link", name=second, exact=True)).to_be_visible()
                expect(summary.get_by_role("row")).to_have_count(3)
                if width == 390:
                    assert first_link.bounding_box()["height"] >= 44

                step = f"{width}px apply exact lineage with keyboard"
                tab_to(page, lineage)
                page.keyboard.type(first)
                tab_to(page, submit)
                with page.expect_response(lambda res: cost_response(res, {"group_by": "key_lineage", "key_lineage_id": first})) as filtered:
                    page.keyboard.press("Enter")
                assert filtered.value.ok
                expect(summary.get_by_role("row")).to_have_count(2)
                expect(summary.get_by_text("TWD 250", exact=True)).to_be_visible()
                details = page.get_by_role("table", name="逐筆成本明細")
                expect(details.get_by_role("row")).to_have_count(3)
                for key_id in (original_id, rotated_id):
                    row = details.get_by_role("row").filter(has_text=f"Key ID {key_id}")
                    expect(row.get_by_text(f"譜系 {first}", exact=True)).to_be_visible()
                expect(lineage).to_have_value(first)

                step = f"{width}px responsive layout"
                assert page.evaluate("(width) => innerWidth === width && document.documentElement.scrollWidth <= width", width)
                if width == 390:
                    assert all(control.bounding_box()["height"] >= 44 for control in (lineage, group, submit))
                page.close()
        finally:
            browser.close()
except Exception as error:
    sys.exit(f"{step} ({type(error).__name__})")
