package currents.module

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.awaitHorizontalTouchSlopOrCancellation
import androidx.compose.foundation.gestures.drag
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.foundation.lazy.staggeredgrid.LazyVerticalStaggeredGrid
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridCells
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridItemSpan
import androidx.compose.foundation.lazy.staggeredgrid.rememberLazyStaggeredGridState
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.unit.dp
import skip.lib.Array
import skip.ui.ComposeContext
import skip.ui.View

@Composable
@OptIn(ExperimentalMaterial3Api::class)
internal fun StaggeredGallery(context: ComposeContext, columns: Int, spacing: Double, saves: Array<Save>,
                             header: View?, pinnedHeader: View?, footer: View, sectionsTitle: View?, sectionsRail: View?,
                             savesTitle: View?, refreshing: Boolean, onRefresh: () -> Unit, card: (Save) -> View) {
    PullToRefreshBox(isRefreshing = refreshing, onRefresh = onRefresh, modifier = context.modifier.fillMaxSize()) {
        val state = rememberLazyStaggeredGridState()
        val pinned = remember(state) {
            derivedStateOf {
                val tabs = state.layoutInfo.visibleItemsInfo.firstOrNull { it.key == "profileTabs" }
                if (tabs != null) tabs.offset.y < 0 else state.firstVisibleItemIndex > 1
            }
        }
        LazyVerticalStaggeredGrid(
            state = state,
            columns = StaggeredGridCells.Fixed(columns),
            modifier = Modifier.fillMaxSize(),
            horizontalArrangement = Arrangement.spacedBy(spacing.dp),
            verticalItemSpacing = spacing.dp,
            contentPadding = PaddingValues(horizontal = spacing.dp)
        ) {
            if (savesTitle != null && header != null) {
                item(key = "collectionHeader", span = StaggeredGridItemSpan.FullLine) { header.Compose(context.content()) }
            }
            if (sectionsTitle != null && sectionsRail != null) {
                item(key = "sectionsTitle", span = StaggeredGridItemSpan.FullLine) { sectionsTitle.Compose(context.content()) }
                item(key = "sectionsRail", span = StaggeredGridItemSpan.FullLine) { sectionsRail.Compose(context.content()) }
            }
            item(key = "header", span = StaggeredGridItemSpan.FullLine) { (savesTitle ?: header)?.Compose(context.content()) }
            if (pinnedHeader != null) {
                item(key = "profileTabs", span = StaggeredGridItemSpan.FullLine) {
                    Box(modifier = if (pinned.value) Modifier.clearAndSetSemantics {} else Modifier) {
                        pinnedHeader.Compose(context.content())
                    }
                }
            }
            items(saves.count, key = { saves[it].uri }) { card(saves[it]).Compose(context.content()) }
            item(key = "footer", span = StaggeredGridItemSpan.FullLine) { footer.Compose(context.content()) }
        }
        if (pinnedHeader != null && pinned.value) {
            Box(modifier = Modifier.align(Alignment.TopCenter).fillMaxWidth()) {
                pinnedHeader.Compose(context.content())
            }
        }
    }
}

@Composable
@OptIn(ExperimentalMaterial3Api::class, androidx.compose.foundation.ExperimentalFoundationApi::class)
internal fun ProfileCollectionsGrid(context: ComposeContext, items: Array<CollectionItem>,
                                    header: View, tabs: View, footer: View,
                                    refreshing: Boolean, onRefresh: () -> Unit, card: (CollectionItem) -> View) {
    PullToRefreshBox(isRefreshing = refreshing, onRefresh = onRefresh, modifier = context.modifier.fillMaxSize()) {
        LazyVerticalGrid(
            columns = GridCells.Adaptive(146.dp),
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(horizontal = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            item(key = "profileHeader", span = { GridItemSpan(maxLineSpan) }) { header.Compose(context.content()) }
            stickyHeader(key = "profileTabs") { tabs.Compose(context.content()) }
            items(items.count, key = { items[it].uri }) { card(items[it]).Compose(context.content()) }
            item(key = "collectionStatus", span = { GridItemSpan(maxLineSpan) }) { footer.Compose(context.content()) }
        }
    }
}

@Composable
@OptIn(ExperimentalMaterial3Api::class)
internal fun CollectionBrowserGrid(context: ComposeContext, items: Array<CollectionItem>,
                                   unsortedTitle: View, unsortedRail: View, collectionsTitle: View, footer: View,
                                   refreshing: Boolean, onRefresh: () -> Unit, card: (CollectionItem) -> View) {
    PullToRefreshBox(isRefreshing = refreshing, onRefresh = onRefresh, modifier = context.modifier.fillMaxSize()) {
        LazyVerticalGrid(
            columns = GridCells.Adaptive(146.dp),
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            item(key = "unsortedTitle", span = { GridItemSpan(maxLineSpan) }) { unsortedTitle.Compose(context.content()) }
            item(key = "unsortedRail", span = { GridItemSpan(maxLineSpan) }) { unsortedRail.Compose(context.content()) }
            item(key = "collectionsTitle", span = { GridItemSpan(maxLineSpan) }) { collectionsTitle.Compose(context.content()) }
            items(items.count, key = { items[it].uri }) { card(items[it]).Compose(context.content()) }
            item(key = "collectionStatus", span = { GridItemSpan(maxLineSpan) }) { footer.Compose(context.content()) }
        }
    }
}

@Composable
@OptIn(ExperimentalMaterial3Api::class)
internal fun SquareGallery(context: ComposeContext, columns: Int, saves: Array<Save>, header: View?,
                           sectionsTitle: View?, sectionsRail: View?, savesTitle: View?, footer: View,
                           refreshing: Boolean, onRefresh: () -> Unit, selecting: Boolean,
                           beginSweep: () -> Unit, sweep: (Int, Int) -> Unit, card: (Save) -> View) {
    val state = rememberLazyGridState()
    val latestBegin = rememberUpdatedState(beginSweep)
    val latestSweep = rememberUpdatedState(sweep)
    val firstSave = (if (sectionsTitle != null && sectionsRail != null) 2 else 0) +
        (if (header != null) 1 else 0) + (if (savesTitle != null) 1 else 0)
    val latestCount = rememberUpdatedState(saves.count)
    val selectionGesture = if (selecting) Modifier.pointerInput(state, firstSave) {
        fun indexAt(position: Offset): Int? {
            return state.layoutInfo.visibleItemsInfo.firstOrNull { item ->
                item.index - firstSave in 0 until latestCount.value &&
                    position.x >= item.offset.x && position.x < item.offset.x + item.size.width &&
                    position.y >= item.offset.y && position.y < item.offset.y + item.size.height
            }?.let { it.index - firstSave }
        }
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false)
            val start = indexAt(down.position) ?: return@awaitEachGesture
            val horizontal = awaitHorizontalTouchSlopOrCancellation(down.id) { change, _ -> change.consume() }
                ?: return@awaitEachGesture
            latestBegin.value()
            latestSweep.value(start, indexAt(horizontal.position) ?: start)
            drag(horizontal.id) { change ->
                indexAt(change.position)?.let { latestSweep.value(start, it) }
                change.consume()
            }
        }
    } else Modifier
    PullToRefreshBox(isRefreshing = refreshing, onRefresh = onRefresh, modifier = context.modifier.fillMaxSize()) {
        LazyVerticalGrid(
            columns = GridCells.Fixed(columns),
            state = state,
            modifier = Modifier.fillMaxSize().then(selectionGesture),
            contentPadding = PaddingValues(horizontal = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(2.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            if (header != null) {
                item(key = "collectionHeader", span = { GridItemSpan(maxLineSpan) }) { header.Compose(context.content()) }
            }
            if (sectionsTitle != null && sectionsRail != null) {
                item(key = "sectionsTitle", span = { GridItemSpan(maxLineSpan) }) { sectionsTitle.Compose(context.content()) }
                item(key = "sectionsRail", span = { GridItemSpan(maxLineSpan) }) { sectionsRail.Compose(context.content()) }
            }
            if (savesTitle != null) {
                item(key = "savesTitle", span = { GridItemSpan(maxLineSpan) }) { savesTitle.Compose(context.content()) }
            }
            items(saves.count, key = { saves[it].uri }) { card(saves[it]).Compose(context.content()) }
            item(key = "footer", span = { GridItemSpan(maxLineSpan) }) { footer.Compose(context.content()) }
        }
    }
}
