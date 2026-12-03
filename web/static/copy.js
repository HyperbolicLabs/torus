// Progressive enhancement: reveal Copy buttons and copy their target's text.
document.querySelectorAll("button[data-copy]").forEach(function (b) {
  var src = document.querySelector(b.dataset.copy);
  if (!src || !navigator.clipboard) return;
  b.hidden = false;
  b.addEventListener("click", function () {
    navigator.clipboard.writeText(src.textContent.trim()).then(function () {
      b.textContent = "Copied";
      setTimeout(function () { b.textContent = "Copy"; }, 1500);
    });
  });
});
