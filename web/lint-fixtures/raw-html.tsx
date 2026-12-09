export function RawHtml({ title }: { title: string }) {
  return <div dangerouslySetInnerHTML={{ __html: title }} />;
}

export function write(node: HTMLElement, title: string) {
  node.innerHTML = title;
  node.insertAdjacentHTML('beforeend', title);
}
