const dialogs = []
let previousOverflow
const controls = 'a[href], button, input, select, textarea, iframe, [tabindex], [contenteditable="true"]'

function focusable(dialog) {
  return [...dialog.querySelectorAll(controls)].filter(el =>
    el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length && getComputedStyle(el).visibility === 'visible')
}

export function activateDialog(dialog, escape) {
  const opener = document.activeElement
  const entry = { dialog, opener }
  if (!dialogs.length) {
    previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
  }
  dialogs.push(entry)

  const current = () => dialogs.at(-1) === entry
  const focusInside = () => (focusable(dialog)[0] || dialog).focus()
  const keepFocus = event => {
    if (current() && !dialog.contains(event.target)) focusInside()
  }
  const onKey = event => {
    if (!current() || event.defaultPrevented) return
    if (event.key === 'Escape') {
      escape()
    } else if (event.key === 'Tab') {
      const items = focusable(dialog)
      const idx = items.indexOf(document.activeElement)
      if (!items.length || idx < 0 || (event.shiftKey ? idx === 0 : idx === items.length - 1)) {
        event.preventDefault()
        const target = (event.shiftKey ? items.at(-1) : items[0]) || dialog
        target.focus()
      }
    }
  }
  document.addEventListener('keydown', onKey)
  document.addEventListener('focusin', keepFocus)
  focusInside()
  return () => {
    const wasCurrent = current()
    document.removeEventListener('keydown', onKey)
    document.removeEventListener('focusin', keepFocus)
    dialogs.splice(dialogs.indexOf(entry), 1)
    if (!dialogs.length) document.body.style.overflow = previousOverflow
    if (wasCurrent) {
      const parent = dialogs.at(-1)?.dialog
      if (opener?.isConnected && (!parent || parent.contains(opener))) opener.focus()
      else if (parent) (focusable(parent)[0] || parent).focus()
    }
  }
}
