import { createRoot } from "react-dom/client";
import GlyphSwell from "@/components/ui/glyph-swell";

const colors: [string, string, string] = ["#080808", "#aaa", "#fff"];
const host = document.getElementById("invite-background");

if (host) {
  createRoot(host).render(<GlyphSwell colors={colors} className="size-full" />);
}

const form = document.querySelector<HTMLFormElement>("#invite-form");
const field = document.querySelector<HTMLInputElement>("#invite");
const error = document.getElementById("invite-error");
const submit = form?.querySelector<HTMLButtonElement>('button[type="submit"]');

if (form && field && error && submit) {
  const showError = (message: string, invalid = false) => {
    error.hidden = !message;
    error.textContent = message;
    if (invalid) field.setAttribute("aria-invalid", "true");
    else field.removeAttribute("aria-invalid");
    if (message) field.setAttribute("aria-describedby", error.id);
    else field.removeAttribute("aria-describedby");
  };

  field.addEventListener("input", () => showError(""));
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (submit.disabled) return;

    const invite = field.value;
    submit.disabled = true;
    showError("");
    try {
      const response = await fetch(form.action, {
        method: "POST",
        headers: { Accept: "text/plain" },
        body: new URLSearchParams({ invite }),
      });
      if (response.status === 204) {
        window.location.assign("/");
      } else if (response.status === 401) {
        const message = (await response.text()).trim();
        if (field.value === invite) {
          showError(message, true);
          field.focus();
        }
      } else {
        showError("Could not sign in. Try again.");
      }
    } catch {
      showError("Could not sign in. Try again.");
    } finally {
      submit.disabled = false;
    }
  });
}
