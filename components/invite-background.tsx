import { createRoot } from "react-dom/client";
import GlyphSwell from "@/components/ui/glyph-swell";

const colors: [string, string, string] = ["#080808", "#aaa", "#fff"];
const host = document.getElementById("invite-background");

if (host) {
  createRoot(host).render(<GlyphSwell colors={colors} className="size-full" />);
}
