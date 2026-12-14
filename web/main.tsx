import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { Providers } from "@/components/providers";
import { applyTheme, usePrefs } from "@/lib/prefs";
import { router } from "./router";
import "./styles/app.css";

applyTheme(usePrefs.getState());
usePrefs.subscribe(applyTheme);

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root");

createRoot(root).render(
  <StrictMode>
    <Providers>
      <RouterProvider router={router} />
    </Providers>
  </StrictMode>
);
