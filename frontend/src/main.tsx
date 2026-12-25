import '@fontsource-variable/schibsted-grotesk'
import '@fontsource/commit-mono/latin-400.css'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import './styles.css'
import { applyMotion, initialMotion } from './ui/motion'

applyMotion(initialMotion())

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
