const grid = document.getElementById("mediaGrid");
const searchInput = document.getElementById("searchInput");
const buttons = document.querySelectorAll(".category-button");
const addButton = document.getElementById("addButton");
const typeFilter = document.getElementById("typeFilter");
const statusFilter = document.getElementById("statusFilter");
const ratingFilter = document.getElementById("ratingFilter");
const sortFilter = document.getElementById("sortFilter");
const openStats = document.getElementById("openStats");
const statsPage = document.getElementById("statsPage");
const statsContent = document.getElementById("statsContent");
const closeStats = document.getElementById("closeStats");
const importBackup = document.getElementById("importBackup");
const importFile = document.getElementById("importFile");
const libraryFeedback = document.getElementById("libraryFeedback");

const discover = document.getElementById("discover");
const discoverSearch = document.getElementById("discoverSearch");
const discoverContent = document.getElementById("discoverContent");
const closeDiscoverBtn = document.getElementById("closeDiscover");

const rateModal = document.getElementById("rateModal");
const rateForm = document.getElementById("rateForm");
const rateCover = document.getElementById("rateCover");
const rateTitle = document.getElementById("rateTitle");
const rateType = document.getElementById("rateType");
const rateStars = document.getElementById("rateStars");
const ratePreviewStars = document.getElementById("ratePreviewStars");
const rateValue = document.getElementById("rateValue");
const addStatus = document.getElementById("addStatus");
const addNotes = document.getElementById("addNotes");
const rateError = document.getElementById("rateError");
const saveRate = document.getElementById("saveRate");
const cancelRate = document.getElementById("cancelRate");

const detailModal = document.getElementById("detailModal");
const detailForm = document.getElementById("detailForm");
const detailCover = document.getElementById("detailCover");
const detailTitle = document.getElementById("detailTitle");
const detailType = document.getElementById("detailType");
const detailPreviewStars = document.getElementById("detailPreviewStars");
const detailStars = document.getElementById("detailStars");
const detailValue = document.getElementById("detailValue");
const detailStatus = document.getElementById("detailStatus");
const detailNotes = document.getElementById("detailNotes");
const detailError = document.getElementById("detailError");
const saveDetail = document.getElementById("saveDetail");
const cancelDetail = document.getElementById("cancelDetail");

const SECTION_ORDER = ["Anime", "Movies", "Series", "Games"];

let items = [];
let activeType = "All";
let deleteDialog;
let deleteToastTimer;

function askDelete(itemTitle){
  if(!deleteDialog){
    const overlay = document.createElement("div");
    overlay.className= "delete-confirm-model";
    overlay.hidden = true;
    overlay.innerHTML = `
     <section class="delete-confirm-dialog" role="alertdialog" aria-modal="true"
        aria-labelledby="deleteConfirmTitle" aria-describedby="deleteConfirmDescription">
        <span class="delete-confirm-icon" aria-hidden="true"></span>
        <h2 class="delete-confirm-title" id="deleteConfirmTitle"></h2>
        <p class="delete-confirm-description" id="deleteConfirmDescription">
          This will remove it from your MediaLog library. You can't undo this action.
        </p>
        <div class="delete-confirm-actions">
          <button type="button" data-cancel>Keep item</button>
          <button type="button" class="delete-confirm-danger" data-confirm>Delete item</button>
        </div>
      </section>
    `;
    document.body.appendChild(overlay);
    deleteDialog = {
      overlay,
      title: overlay.querySelector("#deleteConfirmTitle"),
      cancel: overlay.querySelector("[data-cancel]"),
      confirm: overlay.querySelector("[data-confirm]"),
    };
  }

  const { overlay, title, cancel, confirm } = deleteDialog;
  title.textContent = `Delete "${itemTitle}"?`;
  overlay.hidden = false;
  document.body.style.overflow = "hidden";

  return new Promise((resolve) => {
    function finish(approve){
      overlay.hidden = true;
      document.body.style.overflow = "";
      document.removeEventListener("keydown", onKeyDown);
      cancel.onclick = null;
      confirm.onclick = null;
      overlay.onclick = null;
      resolve(approve);
    }

    function onKeyDown(event){
      if (event.key === "Escape") finish(false);
    }

    cancel.onclick = () => finish(false);
    confirm.onclick = () => finish(true);
    overlay.onclick = (event) => {
      if (event.target === overlay) finish(false);
    };
    document.addEventListener("keydown", onKeyDown);
    cancel.focus();
  });
}

function showDeleteToast(message, isError = false){
  let toast = document.getElementById("deleteToast");
  if (!toast){
    toast = document.createElement("div")
    toast.id = "deleteToast";
    toast.className = "delete-toast";
    toast.hidden = true;
    document.body.appendChild(toast);
  }

  toast.textContent = message;
  toast.classList.toggle("is-error", isError);
  toast.setAttribute("role", isError ? "alert" : "status");
  toast.hidden = false;

  clearTimeout(deleteToastTimer);
  deleteToastTimer = setTimeout(() => {
    toast.hidden = true;
  }, 3600);
}

async function loadItems() {
  const res = await fetch("/api/items");
  items = await res.json();
  render();
}

function createCard(item) {
  const card = document.createElement("article");
  card.className = "media-card media-item";
  card.tabIndex = 0;
  card.setAttribute("role", "button");
  card.setAttribute("aria-label", `View details for ${item.title}`);
  card.addEventListener("click", () => openDetail(item));
  card.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      openDetail(item);
    }
  });

  if (item.cover) {
    const img = document.createElement("img");
    img.className = "cover";
    img.src = item.cover;
    img.alt = item.title;
    card.appendChild(img);
  }

  const info = document.createElement("div");
  info.className = "info";

  const title = document.createElement("h2");
  title.className = "title";
  title.textContent = item.title;

  const stars = document.createElement("span");
  stars.className = "stars";
  stars.style.setProperty("--rating", item.rating);

  info.append(title, stars);

  const del = document.createElement("button");
  del.className = "delete-btn";
  del.textContent = "×";
  del.title = "Delete";
del.addEventListener("click", async (e) => {
  e.stopPropagation();

  if (!(await askDelete(item.title))) return;

  try {
    const response = await fetch(`/api/items/${item.id}`, { method: "DELETE" });
    if (!response.ok) throw new Error();

    await loadItems();
    showDeleteToast(`“${item.title}” was removed from your library.`);
  } catch {
    showDeleteToast("Could not delete this item. Please try again.", true);
  }
});
  card.append(info, del);
  return card;
}

function render() {
  grid.querySelectorAll(".media-item").forEach((el) => el.remove());

  const query = searchInput.value.trim().toLowerCase();

  const minimumRating = Number(ratingFilter.value);
  const visibleItems = items
    .filter((item) => activeType === "All" || item.type === activeType)
    .filter(
      (item) =>
        statusFilter.value === "All" || item.status === statusFilter.value,
    )
    .filter(
      (item) =>
        minimumRating === 0 ||
        (item.rating != null && item.rating >= minimumRating),
    )
    .filter((item) => item.title.toLowerCase().includes(query))
    .sort((a, b) => {
      if (sortFilter.value === "oldest")
        return new Date(a.createdAt) - new Date(b.createdAt);
      if (sortFilter.value === "rating")
        return (b.rating ?? -1) - (a.rating ?? -1);
      if (sortFilter.value === "title") return a.title.localeCompare(b.title);
      return new Date(b.createdAt) - new Date(a.createdAt);
    });
  visibleItems.forEach((item) => grid.appendChild(createCard(item)));
}

buttons.forEach((btn) => {
  btn.addEventListener("click", () => {
    buttons.forEach((b) => b.classList.remove("active"));
    btn.classList.add("active");
    activeType = btn.dataset.type;
    typeFilter.value = activeType;
    render();
  });
});

searchInput.addEventListener("input", render);
typeFilter.addEventListener("change", () => {
  activeType = typeFilter.value;
  buttons.forEach((button) =>
    button.classList.toggle("active", button.dataset.type === activeType),
  );
  render();
});
statusFilter.addEventListener("change", render);
ratingFilter.addEventListener("change", render);
sortFilter.addEventListener("change", render);

function showStatsCard(label, value) {
  const card = document.createElement("article");
  card.className = "stats-card";
  const title = document.createElement("span");
  title.textContent = label;
  const number = document.createElement("strong");
  number.textContent = value;
  card.append(title, number);
  statsContent.appendChild(card);
}

openStats.addEventListener("click", async () => {
  statsContent.replaceChildren();
  statsPage.hidden = false;
  try {
    const res = await fetch("/api/stats");
    if (!res.ok) throw new Error();
    const stats = await res.json();
    [
      ["Games", stats.games],
      ["Anime", stats.anime],
      ["Movies", stats.movies],
      ["Series", stats.series],
      ["Completed", stats.completed],
      ["Planned", stats.planned],
      ["In progress", stats.inProgress],
      ["Dropped", stats.dropped],
      [
        "Average rating",
        Number.isFinite(stats.averageRating)
          ? stats.averageRating.toFixed(2)
          : "—",
      ],
    ].forEach(([label, value]) => showStatsCard(label, value));
  } catch {
    showStatsCard("Statistics", "Could not load");
  }
});
closeStats.addEventListener("click", () => {
  statsPage.hidden = true;
});

function showLibraryFeedback(message, isError = false) {
  libraryFeedback.textContent = message;
  libraryFeedback.classList.toggle("is-error", isError);
  libraryFeedback.hidden = false;
}

importBackup.addEventListener("click", () => importFile.click());
importFile.addEventListener("change", async () => {
  const file = importFile.files[0];
  if (!file) return;

  try {
    const response = await fetch("/api/import", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: await file.text(),
    });
    if (!response.ok) {
      const message = await response.text();
      throw new Error(message || "Could not import this JSON file.");
    }

    const summary = await response.json();
    await loadItems();
    showLibraryFeedback(
      `Import complete: ${summary.imported} added, ${summary.skipped} already in your library.`,
    );
  } catch (error) {
    showLibraryFeedback(error.message || "Could not import this JSON file.", true);
  } finally {
    importFile.value = "";
  }
});

let discoverTimer = null;
let discoverRequest = 0;

function showDiscoverMessage(text) {
  const p = document.createElement("p");
  p.className = "discover-message";
  p.textContent = text;
  discoverContent.replaceChildren(p);
}

function openDiscover() {
  discover.hidden = false;
  document.body.style.overflow = "hidden";
  discoverSearch.value = "";
  loadDiscover();
  discoverSearch.focus();
}

function closeDiscover() {
  discover.hidden = true;
  document.body.style.overflow = "";
}

async function loadDiscover() {
  const q = discoverSearch.value.trim();
  const requestId = ++discoverRequest;

  showDiscoverMessage("Loading...");

  try {
    const params = new URLSearchParams({ type: activeType });
    if (q.length >= 2) params.set("q", q);
    const res = await fetch(`/api/discover?${params}`);
    if (!res.ok) throw new Error("Request failed");

    const data = await res.json();
    if (requestId !== discoverRequest) return;
    renderDiscover(data, q.length >= 2 ? q : "");
  } catch {
    if (requestId === discoverRequest) {
      showDiscoverMessage("Could not load. Is the server running?");
    }
  }
}

function markAdded(card) {
  card.disabled = true;

  const badge = document.createElement("span");
  badge.className = "added-badge";
  badge.textContent = "Added";
  card.appendChild(badge);
}

function createPickCard(type, item) {
  const card = document.createElement("button");
  card.type = "button";
  card.className = "media-card pick-card";

  const img = document.createElement("img");
  img.className = "cover";
  img.src = item.cover;
  img.alt = item.title;
  img.loading = "lazy";

  const info = document.createElement("div");
  info.className = "info";

  const title = document.createElement("span");
  title.className = "title";
  title.textContent = item.title;
  info.appendChild(title);

  if (item.year) {
    const year = document.createElement("span");
    year.className = "year";
    year.textContent = item.year;
    info.appendChild(year);
  }

  card.append(img, info);

  if (item.added) {
    markAdded(card);
  } else {
    card.addEventListener("click", () => openRate(type, item, card));
  }

  return card;
}

function renderDiscover(data, q) {
  discoverContent.replaceChildren();

  const order =
    activeType !== "All"
      ? [activeType, ...SECTION_ORDER.filter((t) => t !== activeType)]
      : SECTION_ORDER;

  order.forEach((type) => {
    const section = data[type];
    if (!section) return;
    if (q && !section.items.length && !section.error) return;

    const wrap = document.createElement("section");
    wrap.className = "discover-section";

    const heading = document.createElement("h2");
    heading.textContent = type;
    wrap.appendChild(heading);

    if (section.error || !section.items.length) {
      const note = document.createElement("p");
      note.className = "section-note";
      note.textContent = section.error || "Nothing new to show here.";
      wrap.appendChild(note);
    } else {
      const row = document.createElement("div");
      row.className = "pick-row";
      section.items.forEach((item) =>
        row.appendChild(createPickCard(type, item)),
      );
      wrap.appendChild(row);
    }

    discoverContent.appendChild(wrap);
  });

  if (q && !discoverContent.children.length) {
    showDiscoverMessage(`No results for "${q}".`);
  }
}

addButton.addEventListener("click", openDiscover);
closeDiscoverBtn.addEventListener("click", closeDiscover);

discoverSearch.addEventListener("input", () => {
  clearTimeout(discoverTimer);
  discoverTimer = setTimeout(loadDiscover, 400);
});

let pending = null;
let currentRating = 3;

function setRating(value) {
  currentRating = value;
  rateStars.style.setProperty("--rating", value);
  ratePreviewStars.style.setProperty("--rating", value);
  rateValue.textContent = `${value} / 5`;
}

function ratingFromEvent(e) {
  const rect = rateStars.getBoundingClientRect();
  const ratio = (e.clientX - rect.left) / rect.width;
  return Math.min(5, Math.max(0.5, Math.ceil(ratio * 10) / 2));
}

rateStars.addEventListener("mousemove", (e) => {
  rateStars.style.setProperty("--rating", ratingFromEvent(e));
});

rateStars.addEventListener("mouseleave", () => {
  rateStars.style.setProperty("--rating", currentRating);
});

rateStars.addEventListener("click", (e) => setRating(ratingFromEvent(e)));

function openRate(type, item, card) {
  pending = { type, item, card };

  rateCover.src = item.cover;
  rateTitle.textContent = item.title;
  rateType.textContent = item.year ? `${type} · ${item.year}` : type;
  rateError.hidden = true;
  setRating(3);

  addStatus.replaceChildren();
  statusesForType(type).forEach((status) => {
    const option = document.createElement("option");
    option.value = status;
    option.textContent = status.replace("_", " ");
    option.selected = status === "completed";
    addStatus.appendChild(option);
  });
  addNotes.value = "";
  rateModal.hidden = false;
}

function closeRate() {
  rateModal.hidden = true;
  pending = null;
}

cancelRate.addEventListener("click", closeRate);

rateModal.addEventListener("click", (e) => {
  if (e.target === rateModal) closeRate();
});

rateForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!pending) return;

  saveRate.disabled = true;
  saveRate.textContent = "Saving...";
  rateError.hidden = true;

  try {
    const res = await fetch("/api/items", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        title: pending.item.title,
        type: pending.type,
        rating: currentRating,
        status: addStatus.value,
        notes: addNotes.value.trim(),
        coverUrl: pending.item.cover,
        source: pending.item.source,
        externalId: pending.item.externalId,
      }),
    });

    if (res.status === 409) throw new Error("Already in your list.");
    if (!res.ok) throw new Error("Could not save. Try again.");

    const { card } = pending;
    if (discoverSearch.value.trim().length >= 2) markAdded(card);
    else card.remove();

    closeRate();
    loadItems();
  } catch (err) {
    rateError.textContent = err.message;
    rateError.hidden = false;
  } finally {
    saveRate.disabled = false;
    saveRate.textContent = "Add to list";
  }
});

let detailPending = null;
let detailRating = 3;

function statusesForType(type) {
  return type === "Games"
    ? ["planned", "playing", "completed", "dropped", "on_hold"]
    : ["planned", "watching", "completed", "dropped", "on_hold"];
}

function setDetailRating(value) {
  detailRating = value;
  detailStars.style.setProperty("--rating", value);
  detailPreviewStars.style.setProperty("--rating", value);
  detailValue.textContent = `${value} / 5`;
}

function detailRatingFromEvent(e) {
  const rect = detailStars.getBoundingClientRect();
  const ratio = (e.clientX - rect.left) / rect.width;
  return Math.min(5, Math.max(0.5, Math.ceil(ratio * 10) / 2));
}

function openDetail(item) {
  detailPending = item;
  detailCover.src = item.cover;
  detailCover.alt = item.title;
  detailTitle.textContent = item.title;
  detailType.textContent = item.type;
  detailNotes.value = item.notes || "";
detailStatus.replaceChildren();

const defaultStatus = item.status || "completed";

statusesForType(item.type).forEach((status) => {
  const option = document.createElement("option");
  option.value = status;
  option.textContent = status.replace("_", " ");
  option.selected = status === defaultStatus;
  detailStatus.appendChild(option);
});

  if (!detailStatus.value) detailStatus.value = "completed";
  detailError.hidden = true;
  setDetailRating(item.rating ?? 0);
  detailModal.hidden = false;
}

function closeDetail() {
  detailModal.hidden = true;
  detailPending = null;
}

detailStars.addEventListener("mousemove", (e) => {
  detailStars.style.setProperty("--rating", detailRatingFromEvent(e));
});

detailStars.addEventListener("mouseleave", () => {
  detailStars.style.setProperty("--rating", detailRating);
});

detailStars.addEventListener("click", (e) =>
  setDetailRating(detailRatingFromEvent(e)),
);

cancelDetail.addEventListener("click", closeDetail);

detailModal.addEventListener("click", (e) => {
  if (e.target === detailModal) closeDetail();
});

detailForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!detailPending) return;

  saveDetail.disabled = true;
  saveDetail.textContent = "Saving...";
  detailError.hidden = true;

  try {
    const res = await fetch(`/api/items/${detailPending.id}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        rating: detailRating,
        status: detailStatus.value,
        notes: detailNotes.value,
      }),
    });
    if (!res.ok) throw new Error("Could not save changes. Try again.");

    await res.json();
    closeDetail();
    await loadItems();
  } catch (err) {
    detailError.textContent = err.message;
    detailError.hidden = false;
  } finally {
    saveDetail.disabled = false;
    saveDetail.textContent = "Save changes";
  }
});

document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!detailModal.hidden) closeDetail();
  else if (!rateModal.hidden) closeRate();
  else if (!discover.hidden) closeDiscover();
});

loadItems();
