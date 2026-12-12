export async function runTerminalConnection(signal, requestTicket, prepare, open) {
  const ticket = await requestTicket()
  if (signal.aborted) return
  await prepare()
  if (!signal.aborted) open(ticket)
}
