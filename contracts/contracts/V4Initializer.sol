// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

/// @notice Minimal import-free V4 PoolManager interface.
interface IV4PoolManager {
    struct PoolKey {
        address currency0;
        address currency1;
        uint24 fee;
        int24 tickSpacing;
        address hooks;
    }

    function unlock(bytes calldata data) external returns (bytes memory);

    function initialize(
        PoolKey calldata key,
        uint160 sqrtPriceX96
    ) external returns (int24 tick);
}

/// @title V4 Pool Initializer
/// @notice Minimal contract that calls V4 PoolManager.initialize via the unlock callback pattern.
contract V4Initializer {
    IV4PoolManager public immutable poolManager;

    constructor(address _poolManager) {
        poolManager = IV4PoolManager(_poolManager);
    }

    /// @notice Initialize a V4 pool. Called by deployer EOA.
    /// @param tickSpacing tick spacing for the fee tier (60 for 0.30%)
    function initializePool(
        address token0,
        address token1,
        uint24 fee,
        int24 tickSpacing,
        uint160 sqrtPriceX96
    ) external {
        bytes memory data = abi.encode(
            token0, token1, fee, tickSpacing, sqrtPriceX96
        );
        poolManager.unlock(data);
    }

    /// @notice Called by PoolManager during unlock.
    /// @dev Logs before initialization so we can see if unlock works.
    event DebugInitialize(address token0, address token1, uint24 fee, int24 tickSpacing, uint160 sqrtPriceX96);

    function unlockCallback(bytes calldata data) external returns (bytes memory) {
        require(msg.sender == address(poolManager), "not poolManager");
        (address token0, address token1, uint24 fee, int24 tickSpacing, uint160 sqrtPriceX96) =
            abi.decode(data, (address, address, uint24, int24, uint160));

        IV4PoolManager.PoolKey memory key = IV4PoolManager.PoolKey({
            currency0: token0,
            currency1: token1,
            fee: fee,
            tickSpacing: tickSpacing,
            hooks: address(0)
        });

        emit DebugInitialize(token0, token1, fee, tickSpacing, sqrtPriceX96);
        poolManager.initialize(key, sqrtPriceX96);
    }
}
