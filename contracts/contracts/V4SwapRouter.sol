// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";

/// @notice Minimal V4 PoolManager interface for swaps.
interface IV4PoolManager {
    struct PoolKey {
        address currency0;
        address currency1;
        uint24 fee;
        int24 tickSpacing;
        address hooks;
    }

    struct SwapParams {
        bool zeroForOne;
        int256 amountSpecified;
        uint160 sqrtPriceLimitX96;
    }

    function unlock(bytes calldata data) external returns (bytes memory);

    function swap(
        PoolKey calldata key,
        SwapParams calldata params,
        bytes calldata hookData
    ) external returns (int256 delta);

    function settle() external payable returns (uint256 paid);

    function take(address currency, address to, uint256 amount) external;
}

/// @title V4 Swap Router
/// @notice Executes swaps on V4 PoolManager via the unlock/settle/take callback pattern.
/// Keeper EOA calls executeSwap(), which unlocks PoolManager, swaps in the callback,
/// then settles/takes to resolve all deltas.
///
/// BalanceDelta is a packed int256: upper 128 bits = amount0, lower 128 bits = amount1.
/// Negative = user owes (debit), Positive = user receives (credit).
/// After swap: settle debits (input currency), take credits (output currency).
contract V4SwapRouter {
    IV4PoolManager public immutable poolManager;
    address public immutable owner;

    int256 private constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    /// @notice Emitted after a successful swap.
    event SwapExecuted(
        address indexed currency0,
        address indexed currency1,
        uint24 fee,
        int24 tickSpacing,
        bool zeroForOne,
        int256 amountSpecified,
        uint160 sqrtPriceLimitX96,
        uint256 amountOutMinimum,
        int256 delta
    );

    constructor(address _poolManager) {
        poolManager = IV4PoolManager(_poolManager);
        owner = msg.sender;
    }

    /// @notice Execute a swap on V4 PoolManager. Only owner (Keeper) can call.
    /// @param key The pool key
    /// @param zeroForOne Direction of swap: true = currency0→currency1, false = currency1→currency0
    /// @param amountSpecified The amount of the input token (exactInput: positive value)
    /// @param sqrtPriceLimitX96 The price limit for the swap
    /// @param amountOutMinimum Minimum output amount (slippage protection). 0 = no protection.
    function executeSwap(
        IV4PoolManager.PoolKey calldata key,
        bool zeroForOne,
        int256 amountSpecified,
        uint160 sqrtPriceLimitX96,
        uint256 amountOutMinimum
    ) external returns (int256 delta) {
        require(msg.sender == owner, "only owner");

        bytes memory data = abi.encode(key, zeroForOne, amountSpecified, sqrtPriceLimitX96, amountOutMinimum);
        delta = abi.decode(poolManager.unlock(data), (int256));
    }

    /// @notice Called by PoolManager during unlock.
    function unlockCallback(bytes calldata data) external returns (bytes memory) {
        require(msg.sender == address(poolManager), "not poolManager");

        (
            IV4PoolManager.PoolKey memory key,
            bool zeroForOne,
            int256 amountSpecified,
            uint160 sqrtPriceLimitX96,
            uint256 amountOutMinimum
        ) = abi.decode(data, (IV4PoolManager.PoolKey, bool, int256, uint160, uint256));

        IV4PoolManager.SwapParams memory params = IV4PoolManager.SwapParams({
            zeroForOne: zeroForOne,
            amountSpecified: amountSpecified,
            sqrtPriceLimitX96: sqrtPriceLimitX96
        });

        int256 delta = poolManager.swap(key, params, "");

        // Unpack BalanceDelta: upper 128 bits = amount0, lower 128 bits = amount1
        // amount0 and amount1 are signed: negative = user owes (debit), positive = user receives (credit)
        int128 amount0 = int128(delta >> 128);
        int128 amount1 = int128(delta & INT128_MASK);

        // Slippage check: the output must meet the minimum
        if (amountOutMinimum > 0) {
            if (zeroForOne) {
                // We're selling currency0, receiving currency1
                // amount1 is positive (credit) — this is our output
                require(uint128(amount1) >= amountOutMinimum, "insufficient output");
            } else {
                // We're selling currency1, receiving currency0
                // amount0 is positive (credit) — this is our output
                require(uint128(amount0) >= amountOutMinimum, "insufficient output");
            }
        }

        // Settle debits (negative amounts) and take credits (positive amounts).
        // For a standard exactInput swap:
        //   zeroForOne=true: we owe currency0 (amount0<0), we receive currency1 (amount1>0)
        //   zeroForOne=false: we owe currency1 (amount1<0), we receive currency0 (amount0>0)

        if (amount0 < 0) {
            // We owe currency0 to the pool
            _settleCurrency(key.currency0, uint128(-amount0));
        } else if (amount0 > 0) {
            // We receive currency0 from the pool
            poolManager.take(key.currency0, owner, uint128(amount0));
        }

        if (amount1 < 0) {
            // We owe currency1 to the pool
            _settleCurrency(key.currency1, uint128(-amount1));
        } else if (amount1 > 0) {
            // We receive currency1 from the pool
            poolManager.take(key.currency1, owner, uint128(amount1));
        }

        emit SwapExecuted(
            key.currency0,
            key.currency1,
            key.fee,
            key.tickSpacing,
            zeroForOne,
            amountSpecified,
            sqrtPriceLimitX96,
            amountOutMinimum,
            delta
        );

        return abi.encode(delta);
    }

    /// @notice Settle a currency debit (tokens we owe to PoolManager).
    function _settleCurrency(address currency, uint256 amount) internal {
        if (currency == address(0)) {
            // Native ETH: send with the settle call
            poolManager.settle{value: amount}();
        } else {
            // ERC20: transfer from owner → this contract, approve poolManager, then settle
            IERC20(currency).transferFrom(owner, address(this), amount);
            IERC20(currency).approve(address(poolManager), amount);
            poolManager.settle();
        }
    }

    /// @notice Allow owner to recover any tokens sent to this contract by mistake.
    function recoverTokens(address token, uint256 amount) external {
        require(msg.sender == owner, "only owner");
        if (token == address(0)) {
            (bool sent,) = owner.call{value: amount}("");
            require(sent, "ETH transfer failed");
        } else {
            IERC20(token).transfer(owner, amount);
        }
    }

    receive() external payable {}
}