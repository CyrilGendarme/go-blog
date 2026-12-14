// go-blog: copy-link buttons (data-blog-copy="<url>", data-blog-copied="<message>").
document.addEventListener("click", function (e) {
  var b = e.target.closest && e.target.closest("[data-blog-copy]");
  if (!b || !navigator.clipboard) return;
  navigator.clipboard.writeText(b.getAttribute("data-blog-copy")).then(function () {
    var label = b.textContent;
    b.textContent = b.getAttribute("data-blog-copied") || "✓";
    setTimeout(function () { b.textContent = label; }, 2000);
  });
});
