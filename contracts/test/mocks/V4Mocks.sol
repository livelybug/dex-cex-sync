// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

/// @notice The callback interface the router must implement, as the real PoolManager sees it.
interface IUnlockCallback {
    function unlockCallback(bytes calldata data) external returns (bytes memory);
}

/// @notice Shared PoolManager mock scaffolding: unlock calls the router back,
/// sync/settle record how the router settled each currency, and pack builds
/// BalanceDelta-style return values. Version-specific dispatch (swap or
/// modifyLiquidity), recorded params and take() live in the per-file subclasses.
abstract contract MockPoolManagerBase {
    bytes public lastHookData;
    uint256 public settleCount;
    mapping(address => uint256) public syncCount;

    /// @dev Pack two signed amounts into a BalanceDelta-style int256.
    function pack(int128 amount0, int128 amount1) public pure returns (int256) {
        return int256((uint256(uint128(amount0)) << 128) | uint128(amount1));
    }

    function unlock(bytes calldata data) external returns (bytes memory) {
        return IUnlockCallback(msg.sender).unlockCallback(data);
    }

    function sync(address currency) external {
        syncCount[currency]++;
    }

    function settle() external payable returns (uint256 paid) {
        settleCount++;
        paid = msg.value;
    }
}

/// @notice Minimal ERC20 used to observe the router's pulls from the owner.
contract MockERC20 {
    mapping(address => uint256) public balanceOf;
    mapping(address => mapping(address => uint256)) public allowance;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function transfer(address to, uint256 amount) external returns (bool) {
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount;
        return true;
    }

    function approve(address spender, uint256 amount) external returns (bool) {
        allowance[msg.sender][spender] = amount;
        return true;
    }

    function transferFrom(address from, address to, uint256 amount) external returns (bool) {
        allowance[from][msg.sender] -= amount;
        balanceOf[from] -= amount;
        balanceOf[to] += amount;
        return true;
    }
}

/// @notice ERC20 that signals failure by returning false instead of reverting.
contract FalseReturnERC20 {
    mapping(address => uint256) public balanceOf;
    mapping(address => mapping(address => uint256)) public allowance;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function approve(address spender, uint256 amount) external returns (bool) {
        allowance[msg.sender][spender] = amount;
        return true;
    }

    function transfer(address, uint256) external pure returns (bool) {
        return false;
    }

    function transferFrom(address, address, uint256) external pure returns (bool) {
        return false;
    }
}
