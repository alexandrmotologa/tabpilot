import { describe, expect, it } from "vitest";
import { captureDomSnapshot, buildCssSelector, flashSelectorInPage } from "../src/content/extractor";
import { extractDeterministicLocal, resolveSchemaDef, validateRequiredFields } from "../src/shared/fallbackExtractor";
import { isRestrictedTabUrl } from "../src/shared/types";

describe("DOM Capture & Security Exclusions", () => {
  it("skips password fields, credit card inputs, and hidden elements", () => {
    document.title = "Lead Profile - Acme Corp";
    document.body.innerHTML = `
      <main>
        <h1 id="contact-name">Marcus Holloway</h1>
        <p data-field="Company">Acme Robotics</p>
        <a id="mail" href="mailto:marcus@acmerobotics.example">marcus@acmerobotics.example</a>
        <input type="password" name="user_password" value="super-secret-123" />
        <input type="text" autocomplete="cc-number" value="4111111111111111" />
        <div hidden>Hidden secret token</div>
      </main>
    `;

    const snapshot = captureDomSnapshot(document, window.location);
    expect(snapshot.rawText).toContain("Marcus Holloway");
    expect(snapshot.rawText).toContain("marcus@acmerobotics.example");
    expect(snapshot.rawText).not.toContain("super-secret-123");
    expect(snapshot.rawText).not.toContain("4111111111111111");
    expect(snapshot.rawText).not.toContain("Hidden secret token");

    const nameEl = document.getElementById("contact-name")!;
    expect(buildCssSelector(nameEl)).toBe("#contact-name");
    expect(flashSelectorInPage("#contact-name")).toBe(true);
  });

  it("extracts CRM_LEAD fields deterministically with selectors", () => {
    document.title = "Elena Vance | Northstar";
    document.body.innerHTML = `
      <h1>Elena Vance</h1>
      <table>
        <tr><th>Role</th><td>VP of Operations</td></tr>
        <tr><th>Company</th><td>Northstar Logistics</td></tr>
      </table>
      <a id="lead-email" href="mailto:elena@northstar.example">elena@northstar.example</a>
      <a id="lead-phone" href="tel:+14155550199">+1 415 555 0199</a>
      <p id="intent">Need an automated intake pipeline for 60 regional sales reps.</p>
    `;

    const snap = captureDomSnapshot(document, window.location);
    const res = extractDeterministicLocal("CRM_LEAD", [], snap);

    expect(res.fields.fullName).toBe("Elena Vance");
    expect(res.fields.roleTitle).toBe("VP of Operations");
    expect(res.fields.company).toBe("Northstar Logistics");
    expect(res.fields.email).toBe("elena@northstar.example");
    expect(res.fields.phone).toBe("+14155550199");
    expect(res.evidence.email.selector).toBe("#lead-email");
    expect(res.needsHumanInput).toEqual([]);
  });

  it("detects restricted internal Chrome URLs", () => {
    expect(isRestrictedTabUrl("chrome://extensions")).toBe(true);
    expect(isRestrictedTabUrl("about:blank")).toBe(true);
    expect(isRestrictedTabUrl("https://chromewebstore.google.com/detail/xyz")).toBe(true);
    expect(isRestrictedTabUrl("http://127.0.0.1:8787/")).toBe(false);
    expect(isRestrictedTabUrl("https://app.example.com/lead/1")).toBe(false);
  });

  it("validates required fields and enforces verbatim flag on custom sensitive kinds", () => {
    const custom = [
      { key: "vendorEmail", label: "Vendor Email", kind: "email" as const, required: true },
      { key: "notes", label: "Notes", kind: "text" as const },
    ];
    const resolved = resolveSchemaDef("CUSTOM", custom);
    expect(resolved.fields[0].verbatim).toBe(true);
    expect(resolved.fields[1].verbatim).toBe(false);

    expect(validateRequiredFields("CUSTOM", custom, { vendorEmail: "" })).toEqual(["vendorEmail"]);
    expect(validateRequiredFields("CUSTOM", custom, { vendorEmail: "a@b.test" })).toEqual([]);
  });
});
