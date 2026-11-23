package currents.module

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.staggeredgrid.LazyVerticalStaggeredGrid
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridCells
import androidx.compose.foundation.lazy.staggeredgrid.StaggeredGridItemSpan
import androidx.compose.foundation.lazy.staggeredgrid.rememberLazyStaggeredGridState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.Composable
import androidx.compose.ui.unit.dp
import skip.lib.Array
import skip.ui.ComposeContext
import skip.ui.View

@Composable
internal fun StaggeredGallery(context: ComposeContext, columns: Int, saves: Array<Save>,
                             header: View, footer: View, onScrollDirection: ((Boolean) -> Unit)?, card: (Save) -> View) {
    val state = rememberLazyStaggeredGridState()
    if (onScrollDirection != null) {
        LaunchedEffect(state) {
            snapshotFlow { !state.canScrollBackward || !state.lastScrolledForward }
                .collect { onScrollDirection(it) }
        }
    }
    LazyVerticalStaggeredGrid(
        state = state,
        columns = StaggeredGridCells.Fixed(columns),
        modifier = context.modifier.fillMaxSize(),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalItemSpacing = 16.dp,
        contentPadding = PaddingValues(horizontal = 8.dp)
    ) {
        item(key = "header", span = StaggeredGridItemSpan.FullLine) { header.Compose(context.content()) }
        items(saves.count, key = { saves[it].uri }) { card(saves[it]).Compose(context.content()) }
        item(key = "footer", span = StaggeredGridItemSpan.FullLine) { footer.Compose(context.content()) }
    }
}
