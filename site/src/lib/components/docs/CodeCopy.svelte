<script lang="ts">
  // Installs one copy button per rendered <pre> after mount, with the same
  // clipboard-first and textarea-fallback behaviour as CopyButton.
  let { container, content, label, copied }: { container?: HTMLElement; content: string; label: string; copied: string } = $props();

  async function copyText(text: string): Promise<boolean> {
    try {
      if (!navigator.clipboard?.writeText) throw new Error("clipboard unavailable");
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return false;
    }
  }

  $effect(() => {
    // content is read so a client-side navigation to another doc reinstalls the buttons.
    void content;
    const root = container;
    if (!root) return;

    const disposers: (() => void)[] = [];

    for (const pre of root.querySelectorAll("pre")) {
      if (pre.closest(".code-frame")) continue;

      const frame = document.createElement("div");
      frame.className = "code-frame";
      pre.replaceWith(frame);
      frame.appendChild(pre);

      const button = document.createElement("button");
      button.type = "button";
      button.className = "copy-btn code-copy";
      button.setAttribute("aria-live", "polite");
      button.textContent = label;
      frame.appendChild(button);

      let fallback: HTMLSpanElement | undefined;
      let box: HTMLTextAreaElement | undefined;
      let timer: ReturnType<typeof setTimeout> | undefined;

      const onClick = async () => {
        const code = pre.querySelector("code")?.textContent ?? pre.textContent ?? "";
        const ok = await copyText(code);
        if (ok) {
          fallback?.remove();
          fallback = undefined;
          box = undefined;
          button.textContent = copied;
          if (timer) clearTimeout(timer);
          timer = setTimeout(() => {
            button.textContent = label;
          }, 1600);
          return;
        }
        button.textContent = label;
        if (!fallback) {
          fallback = document.createElement("span");
          fallback.className = "copy-fallback";
          box = document.createElement("textarea");
          box.readOnly = true;
          box.rows = 3;
          box.setAttribute("aria-label", label);
          fallback.appendChild(box);
          frame.appendChild(fallback);
        }
        if (box) {
          box.value = code;
          requestAnimationFrame(() => {
            box?.focus();
            box?.select();
          });
        }
      };

      button.addEventListener("click", onClick);
      disposers.push(() => {
        button.removeEventListener("click", onClick);
        if (timer) clearTimeout(timer);
        if (frame.parentNode) frame.replaceWith(pre);
      });
    }

    return () => {
      for (const dispose of disposers) dispose();
    };
  });
</script>
