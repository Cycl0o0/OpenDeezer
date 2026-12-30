// Commands may break only between words: each word becomes an unbreakable
// span, so a URL or a package name never splits at a hyphen or a slash. The
// text content (what the copy key copies) is unchanged.
const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

export const words = (command: string) =>
  command
    .split('\n')
    .map((line) => `<span class="line">${line.split(' ').map((w) => `<span class="w">${escape(w)}</span>`).join(' ')}</span>`)
    .join('\n');

// Text with `backticks` around code, as HTML.
export const prose = (s: string) => escape(s).replace(/`([^`]+)`/g, '<code>$1</code>');
