/**
 * For the `onCloseAutoFocus` of a sheet or menu that holds links.
 *
 * A closing surface hands focus back to the control that opened it, and it
 * finishes closing after its exit animation. A link in it can lead to
 * something that takes focus on arrival (a settings card reached by its
 * fragment) before that, and the hand-back would then take the focus the
 * destination was just given. Focus that is already on something is left
 * where it is.
 *
 * An ordinary close still hands back: focus that was inside the surface is on
 * the body once the surface has left the page.
 */
export function keepFocusTakenElsewhere(event: Event) {
  const active = document.activeElement
  if (active && active !== document.body) event.preventDefault()
}
