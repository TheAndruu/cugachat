/** Svelte attachments shared by components. */

/** Move an element to the end of <body> while it is mounted. */
export function portal(node: HTMLElement) {
  document.body.appendChild(node);
  return () => node.remove();
}

/** Call `onNear` when the element comes into view. */
export function nearEnd(onNear: () => void) {
  return (node: HTMLElement) => {
    const o = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) onNear();
    });
    o.observe(node);
    return () => o.disconnect();
  };
}
