// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {V4LiquidityRouter, IV4PoolManager} from "../contracts/V4LiquidityRouter.sol";

/// @notice The callback interface the router must implement, as the real PoolManager sees it.
interface IUnlockCallback {
    function unlockCallback(bytes calldata data) external returns (bytes memory);
}

/// @notice Minimal PoolManager mock: unlock calls the router back, modifyLiquidity
/// records its arguments and returns a BalanceDelta packed from configured owed amounts.
contract MockPoolManager {
    IV4PoolManager.PoolKey public lastKey;
    IV4PoolManager.ModifyLiquidityParams public lastParams;
    bytes public lastHookData;
    uint256 public settleCount;
    mapping(address => uint256) public syncCount;

    int128 public owed0;
    int128 public owed1;

    function setOwed(int128 _owed0, int128 _owed1) external {
        owed0 = _owed0;
        owed1 = _owed1;
    }

    /// @dev Pack two signed amounts into a BalanceDelta-style int256.
    function pack(int128 amount0, int128 amount1) public pure returns (int256) {
        return int256((uint256(uint128(amount0)) << 128) | uint128(amount1));
    }

    function unlock(bytes calldata data) external returns (bytes memory) {
        return IUnlockCallback(msg.sender).unlockCallback(data);
    }

    function modifyLiquidity(
        IV4PoolManager.PoolKey calldata key,
        IV4PoolManager.ModifyLiquidityParams calldata params,
        bytes calldata hookData
    ) external returns (int256 delta) {
        lastKey = key;
        lastParams = params;
        lastHookData = hookData;
        delta = pack(owed0, owed1);
    }

    function sync(address currency) external {
        syncCount[currency]++;
    }

    function settle() external payable returns (uint256 paid) {
        settleCount++;
        paid = msg.value;
    }

    function take(address, address, uint256) external pure {}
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

contract V4LiquidityRouterTest is Test {
    V4LiquidityRouter public router;
    MockPoolManager public poolManager;
    MockERC20 public token0;
    MockERC20 public token1;
    address public owner;
    address public alice;

    IV4PoolManager.PoolKey key;

    function setUp() public {
        owner = address(this);
        alice = makeAddr("alice");

        poolManager = new MockPoolManager();
        router = new V4LiquidityRouter(address(poolManager));
        token0 = new MockERC20();
        token1 = new MockERC20();
        // The router requires currency0 < currency1; addresses from `new` are
        // not order-guaranteed, so keep the test key's currencies sorted.
        if (address(token0) > address(token1)) {
            (token0, token1) = (token1, token0);
        }
        token0.mint(owner, 1_000_000e18);
        token1.mint(owner, 1_000_000e18);
        token0.approve(address(router), type(uint256).max);
        token1.approve(address(router), type(uint256).max);

        key = IV4PoolManager.PoolKey({
            currency0: address(token0),
            currency1: address(token1),
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });
    }

    function testAddLiquidityHappyPath() public {
        poolManager.setOwed(-1e18, -2e18);
        int256 expectedDelta = poolManager.pack(-1e18, -2e18);

        vm.expectEmit(true, true, true, false, address(router));
        emit V4LiquidityRouter.LiquidityAdded(
            address(token0), address(token1), 3000, 60, -887220, 887220, 5e18, expectedDelta
        );

        int256 delta = router.addLiquidity(key, -887220, 887220, 5e18, 1.5e18, 2.5e18);
        assertEq(delta, expectedDelta);

        // modifyLiquidity received the exact pool key
        (address currency0, address currency1, uint24 fee, int24 tickSpacing, address hooks) =
            poolManager.lastKey();
        assertEq(currency0, address(token0));
        assertEq(currency1, address(token1));
        assertEq(fee, 3000);
        assertEq(tickSpacing, 60);
        assertEq(hooks, address(0));

        // ...and the exact position parameters
        (int24 tickLower, int24 tickUpper, int256 liquidityDelta, bytes32 salt) = poolManager.lastParams();
        assertEq(tickLower, -887220);
        assertEq(tickUpper, 887220);
        assertEq(liquidityDelta, int256(5e18));
        assertEq(salt, bytes32(0));
        assertEq(poolManager.lastHookData().length, 0);

        // The router pulled exactly the owed amounts from the owner and settled
        // both currencies: sync, transferFrom owner -> PoolManager, settle.
        assertEq(token0.balanceOf(owner), 1_000_000e18 - 1e18);
        assertEq(token1.balanceOf(owner), 1_000_000e18 - 2e18);
        assertEq(token0.balanceOf(address(poolManager)), 1e18);
        assertEq(token1.balanceOf(address(poolManager)), 2e18);
        assertEq(token0.balanceOf(address(router)), 0);
        assertEq(token1.balanceOf(address(router)), 0);
        assertEq(poolManager.syncCount(address(token0)), 1);
        assertEq(poolManager.syncCount(address(token1)), 1);
        assertEq(poolManager.settleCount(), 2);
    }

    function testAddLiquidityAmount0ExceedsMax() public {
        poolManager.setOwed(-2e18, -1e18);
        vm.expectRevert("amount0 exceeds max");
        router.addLiquidity(key, -887220, 887220, 5e18, 1e18, 2e18);
    }

    function testAddLiquidityAmount1ExceedsMax() public {
        poolManager.setOwed(-1e18, -3e18);
        vm.expectRevert("amount1 exceeds max");
        router.addLiquidity(key, -887220, 887220, 5e18, 1.5e18, 2e18);
    }

    function testAddLiquidityFailsForNonOwner() public {
        vm.prank(alice);
        vm.expectRevert("only owner");
        router.addLiquidity(key, -887220, 887220, 5e18, 1.5e18, 2.5e18);
    }

    function testUnlockCallbackFailsForNonPoolManager() public {
        vm.prank(alice);
        vm.expectRevert("not poolManager");
        router.unlockCallback("");
    }

    function testAddLiquidityZeroLiquidity() public {
        vm.expectRevert("zero liquidity");
        router.addLiquidity(key, -887220, 887220, 0, 1.5e18, 2.5e18);
    }

    function testAddLiquidityTicksNotOrdered() public {
        vm.expectRevert(bytes("tickLower >= tickUpper"));
        router.addLiquidity(key, 887220, -887220, 5e18, 1.5e18, 2.5e18);
    }

    function testAddLiquidityFlippedCurrencies() public {
        IV4PoolManager.PoolKey memory flipped = IV4PoolManager.PoolKey({
            currency0: key.currency1,
            currency1: key.currency0,
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });
        vm.expectRevert(bytes("currency0 >= currency1"));
        router.addLiquidity(flipped, -887220, 887220, 5e18, 1.5e18, 2.5e18);
    }

    function testAddLiquidityTicksMisaligned() public {
        vm.expectRevert(bytes("ticks misaligned"));
        router.addLiquidity(key, -887219, 887220, 5e18, 1.5e18, 2.5e18);
    }

    function testRecoverTokensRevertsWhenTransferReturnsFalse() public {
        FalseReturnERC20 badToken = new FalseReturnERC20();
        badToken.mint(address(router), 1e18);
        vm.expectRevert(bytes("token transfer failed"));
        router.recoverTokens(address(badToken), 1e18);
    }

    function testRecoverTokensHappyPath() public {
        token0.mint(address(router), 1e18);
        router.recoverTokens(address(token0), 1e18);
        assertEq(token0.balanceOf(address(router)), 0);
        assertEq(token0.balanceOf(owner), 1_000_000e18 + 1e18);
    }

    function testRecoverTokensFailsForNonOwner() public {
        vm.prank(alice);
        vm.expectRevert("only owner");
        router.recoverTokens(address(token0), 1e18);
    }

    function testTransferOwnership() public {
        // alice cannot grab ownership
        vm.prank(alice);
        vm.expectRevert("only owner");
        router.transferOwnership(alice);

        // the owner hands ownership over...
        router.transferOwnership(alice);
        assertEq(router.owner(), alice);

        // ...and immediately loses access to the owner-only recoverTokens
        vm.expectRevert("only owner");
        router.recoverTokens(address(token0), 1e18);
    }

    function testRecoverTokensETH() public {
        vm.deal(address(router), 1 ether);
        // The test contract has no receive(), so recovering ETH to owner == address(this) fails
        vm.expectRevert("ETH transfer failed");
        router.recoverTokens(address(0), 1 ether);

        // alice is codeless and accepts the ETH once she owns the router
        router.transferOwnership(alice);
        vm.prank(alice);
        router.recoverTokens(address(0), 1 ether);
        assertEq(alice.balance, 1 ether);
    }
}
