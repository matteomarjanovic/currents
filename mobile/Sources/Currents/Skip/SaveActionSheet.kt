package currents.module

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.SheetValue
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import skip.ui.ComposeContext
import skip.ui.View

// SkipUI's sheet supports a single detent. Let Material own expansion and nested scrolling.
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SaveActionSheet(context: ComposeContext, busy: Boolean, close: () -> Unit, content: View) {
    val saving by rememberUpdatedState(busy)
    val state = rememberModalBottomSheetState(
        skipPartiallyExpanded = false,
        confirmValueChange = { it != SheetValue.Hidden || !saving }
    )
    ModalBottomSheet(sheetState = state, onDismissRequest = { if (!saving) close() }) {
        Box(Modifier.fillMaxHeight()) { content.Compose(context.content()) }
    }
}
