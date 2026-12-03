import {StrictMode} from 'react';
import {createRoot} from 'react-dom/client';
import App from './App.tsx';
import './index.css';

const container = document.getElementById("root");

if (!container) {
  const message =
    'Flo could not start: index.html is missing the <div id="root"> element.';
  const fallback = document.createElement("pre");
  fallback.textContent = message;
  fallback.style.cssText =
    "margin:0;padding:24px;font-family:monospace;font-size:14px;" +
    "color:#0a0a0a;background:#ffffff;white-space:pre-wrap;";
  (document.body ?? document.documentElement).appendChild(fallback);
  console.error(message);
} else {
  createRoot(container).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}
