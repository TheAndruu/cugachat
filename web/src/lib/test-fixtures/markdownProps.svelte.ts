export function markdownProps(streaming: boolean) {
  const props = $state({ text: 'Hello', streaming });
  return props;
}
