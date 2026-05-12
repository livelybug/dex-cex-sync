// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test, console} from "forge-std/Test.sol";
import {USDTBeta} from "../contracts/USDTBeta.sol";

contract USDTBetaTest is Test {
    USDTBeta public token;
    address public owner;
    address public alice;
    address public bob;

    function setUp() public {
        owner = address(this);
        token = new USDTBeta();
        alice = makeAddr("alice");
        bob = makeAddr("bob");
    }

    function testDeployment() public view {
        assertEq(token.name(), "USDT-Beta");
        assertEq(token.symbol(), "USDTB");
        assertEq(token.decimals(), 18);
        assertEq(token.owner(), owner);
        assertEq(token.totalSupply(), 0);
        assertEq(token.MAX_SUPPLY(), 84_000_000_000 * 10 ** 18);
    }

    function testMintByOwner() public {
        uint256 amount = 1_000_000_000 * 10 ** 18;
        token.mint(alice, amount);
        assertEq(token.balanceOf(alice), amount);
        assertEq(token.totalSupply(), amount);
        assertEq(token.totalMinted(), amount);
    }

    function testMintFailsForNonOwner() public {
        uint256 amount = 1_000_000 * 10 ** 18;
        vm.prank(alice);
        vm.expectRevert();
        token.mint(alice, amount);
    }

    function testMintExceedsMaxSupply() public {
        uint256 maxSupply = token.MAX_SUPPLY();
        token.mint(owner, maxSupply);
        assertEq(token.totalSupply(), maxSupply);

        vm.expectRevert(
            abi.encodeWithSelector(
                USDTBeta.ExceedsMaxSupply.selector,
                1,
                0
            )
        );
        token.mint(alice, 1);
    }

    function testTransfer() public {
        uint256 amount = 10000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.transfer(bob, 5000 * 10 ** 18);

        assertEq(token.balanceOf(alice), 5000 * 10 ** 18);
        assertEq(token.balanceOf(bob), 5000 * 10 ** 18);
    }

    function testApproveAndTransferFrom() public {
        uint256 amount = 10000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 3000 * 10 ** 18);

        vm.prank(bob);
        token.transferFrom(alice, bob, 2000 * 10 ** 18);

        assertEq(token.balanceOf(alice), 8000 * 10 ** 18);
        assertEq(token.balanceOf(bob), 2000 * 10 ** 18);
        assertEq(token.allowance(alice, bob), 1000 * 10 ** 18);
    }

    function testBurnWithAllowance() public {
        uint256 amount = 10000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 3000 * 10 ** 18);

        vm.prank(bob);
        token.burn(alice, 2000 * 10 ** 18);

        assertEq(token.balanceOf(alice), 8000 * 10 ** 18);
        assertEq(token.totalSupply(), 8000 * 10 ** 18);
    }
}
