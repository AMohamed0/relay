import { createRoot } from "react-dom/client";
import "./design.css";
import "./app.css";
import "./look.css";
import { App } from "./App";
import { load } from "./state";

createRoot(document.getElementById("app")!).render(<App />);
void load();
