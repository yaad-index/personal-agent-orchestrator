import { mount } from "svelte";
import App from "./Me.svelte";
import "./app.css";
import { apply } from "./lib/theme";

apply();

mount(App, { target: document.getElementById("app")! });
