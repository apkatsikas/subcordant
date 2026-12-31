"""Strip links from Markdown (stdin to stdout), keeping only Discord invites.

mods.ms does not allow external website/GitHub links in product descriptions.
Links are replaced by their text, images by their alt text.
"""

import re
import sys

DISCORD = re.compile(r"https?://(discord\.gg|discord\.com/invite)/", re.I)
REF_DEFINITION = re.compile(r"^ {0,3}\[([^\]]+)\]:[ \t]*(\S+).*\n?", re.M)


def strip_links(text):
    refs = {}

    def collect(match):
        refs[match[1].strip().lower()] = match[2].strip("<>")
        return ""

    def link(label, url):
        return f"[{label}]({url})" if DISCORD.match(url) else label

    def ref_link(match):
        label = match[1].strip()
        url = refs.get((match[2].strip() or label).lower())
        return link(label, url) if url else match[0]

    text = REF_DEFINITION.sub(collect, text)
    # Images go first, so that a badge inside a link becomes a plain text link.
    text = re.sub(r"!\[([^\]]*)\](?:\([^)]*\)|\[[^\]]*\])", lambda m: m[1].strip(), text)
    text = re.sub(r"\[([^\]]+)\]\[([^\]]*)\]", ref_link, text)
    text = re.sub(
        r"\[([^\]]+)\]\(\s*([^)\s]*)[^)]*\)", lambda m: link(m[1].strip(), m[2]), text
    )
    # Whatever is left is a bare URL or an <autolink>.
    return re.sub(
        r"<?https?://[^\s<>)\]`]+>?",
        lambda m: m[0] if DISCORD.match(m[0].lstrip("<")) else "",
        text,
    )


if __name__ == "__main__":
    sys.stdout.write(strip_links(sys.stdin.read()).strip() + "\n")
