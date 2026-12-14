import { createRoot } from "react-dom/client";
import "@xterm/xterm/css/xterm.css";
import "./design.css";
import "./app.css";
import { App } from "./App";
import { load } from "./state";

createRoot(document.getElementById("app")!).render(<App />);
void load();
