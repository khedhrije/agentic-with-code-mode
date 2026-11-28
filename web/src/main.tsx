import React from "react";
import ReactDOM from "react-dom/client";
import { App } from "./App";
import "./styles/corpus/tokens.css";
import "./styles/corpus/components.css";
import "./styles/app.css";

// Thème Corpus : clair par défaut, mémorisé localement.
const stored = window.localStorage.getItem("corpus-theme");
document.documentElement.setAttribute("data-theme", stored === "dark" ? "dark" : "light");

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
